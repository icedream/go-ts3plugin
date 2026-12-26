package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type options struct {
	client          string
	repo            string
	serverDir       string
	serverArchive   string
	serverSHA256    string
	profileTemplate string
	runs            int
	keep            bool
}

func buildPlugins(repo, outputDir string) (string, string, error) {
	pluginDir := filepath.Join(repo, "plugins", "display-url-titles")
	untagged := filepath.Join(outputDir, "display-url-titles-untagged.so")
	tagged := filepath.Join(outputDir, "display-url-titles-tagged.so")
	for _, build := range []struct {
		output string
		tagged bool
	}{
		{output: untagged},
		{output: tagged, tagged: true},
	} {
		args := []string{"build", "-buildmode=c-shared", "-o", build.output}
		if build.tagged {
			args = append(args, "-tags=ts3integration")
		}
		args = append(args, ".")
		command := exec.Command("go", args...)
		command.Dir = pluginDir
		command.Env = os.Environ()
		output, err := command.CombinedOutput()
		if err != nil {
			return "", "", fmt.Errorf("build %s: %w: %s", build.output, err, strings.TrimSpace(string(output)))
		}
	}
	return untagged, tagged, nil
}

func findServerDir(root string) (string, error) {
	if info, err := os.Stat(filepath.Join(root, "ts3server")); err == nil && !info.IsDir() {
		return root, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(root, entry.Name())
		if info, err := os.Stat(filepath.Join(candidate, "ts3server")); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("ts3server binary not found below %s", root)
}

func waitForHTTP(evidence *httpEvidence, client *ownedProcess, root string) error {
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		count := evidence.matchingRequests()
		if count > 1 {
			return fmt.Errorf("expected one HTTP request, got %d", count)
		}
		if count == 1 {
			return nil
		}
		if client.exited() {
			return fmt.Errorf("client exited before HTTP request; see %s", filepath.Join(root, "client.log"))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for HTTP request; see %s", filepath.Join(root, "client.log"))
}

func waitForNegativeControl(session *processSession, client *ownedProcess, evidence *httpEvidence) error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client.exited() {
			return fmt.Errorf("client exited during negative control; see %s", filepath.Join(session.root, "client.log"))
		}
		log := clientLog(session.root)
		for _, marker := range []string{"TS3_TEST_", "Initiating connection:", "Connect to server:"} {
			if strings.Contains(log, marker) {
				return fmt.Errorf("negative control found %q", marker)
			}
		}
		if evidence.matchingRequests() != 0 {
			return fmt.Errorf("negative control made an HTTP request")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if evidence.matchingRequests() != 0 {
		return fmt.Errorf("negative control made an HTTP request")
	}
	return nil
}

func testEnvironment(displayEnv []string, server *serverInstance, runID string) []string {
	return environmentWith(displayEnv,
		"TS3_TEST_RUN_ID="+runID,
		"TS3_TEST_SERVER_HOST=127.0.0.1",
		fmt.Sprintf("TS3_TEST_SERVER_PORT=%d", server.voicePort),
		"TS3_TEST_NICKNAME=test-"+runID,
		"TS3_TEST_IDENTITY=",
		"TS3_TEST_SERVER_PASSWORD=",
	)
}

func runScenario(opts options, runID, pluginPath string, negative bool) (returnErr error) {
	root, err := makeSandbox()
	if err != nil {
		return err
	}
	session := newProcessSession(root)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	finished := make(chan struct{})
	go func() {
		select {
		case <-signals:
			_ = session.close()
		case <-finished:
		}
	}()
	defer func() {
		close(finished)
		signal.Stop(signals)
	}()
	var evidence *httpEvidence
	defer func() {
		if evidence != nil {
			if err := evidence.close(); returnErr == nil && err != nil {
				returnErr = err
			}
		}
		if err := session.close(); returnErr == nil && err != nil {
			returnErr = err
		}
		if returnErr != nil {
			fmt.Printf("artifacts: %s\n", root)
		} else if !opts.keep {
			_ = os.RemoveAll(root)
		}
	}()

	serverRoot := filepath.Join(root, "server")
	if opts.serverDir != "" {
		if err := copyTree(opts.serverDir, serverRoot); err != nil {
			return err
		}
	} else {
		if err := extractServerArchive(opts.serverArchive, opts.serverSHA256, serverRoot); err != nil {
			return err
		}
	}
	serverDir, err := findServerDir(serverRoot)
	if err != nil {
		return err
	}
	server, err := startServer(session, serverDir)
	if err != nil {
		return err
	}

	evidence, err = startHTTPEvidence(runID)
	if err != nil {
		return err
	}

	if opts.profileTemplate != "" {
		if err := copyTree(opts.profileTemplate, filepath.Join(root, "home", ".ts3client")); err != nil {
			return err
		}
	} else if err := os.MkdirAll(filepath.Join(root, "home", ".ts3client", "plugins"), 0700); err != nil {
		return err
	}
	if err := removeClientQueryAddon(root); err != nil {
		return err
	}
	if err := copyPlugin(pluginPath, root); err != nil {
		return err
	}

	displayEnv, err := startDisplay(session)
	if err != nil {
		return err
	}
	clientRunID := runID
	if opts.profileTemplate == "" {
		clientRunID += "-bootstrap"
	}
	env := testEnvironment(displayEnv, server, clientRunID)
	client, err := session.start(
		"ts3client",
		filepath.Join(root, "work"),
		env,
		"client.log",
		opts.client,
		"-nosingleinstance",
	)
	if err != nil {
		return err
	}

	if opts.profileTemplate == "" {
		if err := bootstrapClient(session, client, env); err != nil {
			return err
		}
		if err := client.stop(); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(root, "client.log"), filepath.Join(root, "client-bootstrap.log")); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := removeClientQueryAddon(root); err != nil {
			return err
		}
		env = testEnvironment(displayEnv, server, runID)
		client, err = session.start(
			"ts3client",
			filepath.Join(root, "work"),
			env,
			"client.log",
			opts.client,
			"-nosingleinstance",
		)
		if err != nil {
			return err
		}
	}
	if err := waitForMainWindow(session, client, env); err != nil {
		return err
	}
	if strings.Contains(readText(filepath.Join(root, "client.log")), "libclientquery_plugin") {
		return fmt.Errorf("test client loaded ClientQuery")
	}
	if negative {
		if err := waitForClientMarker(session, client, "Loading plugin: display-url-titles.so"); err != nil {
			return err
		}
		return waitForNegativeControl(session, client, evidence)
	}
	if err := waitForClientEvent(session, client, "INIT_OK", runID); err != nil {
		return err
	}
	if err := sendPluginCommand(env); err != nil {
		return err
	}
	if err := waitForClientEvent(session, client, "GUI_CONNECT_OK", runID); err != nil {
		return err
	}
	if err := waitForEstablished(session, client, runID); err != nil {
		return err
	}

	query, err := connectQuery(server)
	if err != nil {
		return err
	}
	defer query.close()
	lines, err := query.command("clientlist -uid")
	if err != nil {
		return fmt.Errorf("query client list: %w", err)
	}
	record, ok := findClient(lines, "test-"+runID)
	if !ok {
		return fmt.Errorf("test client %s is not present in ServerQuery", "test-"+runID)
	}
	target := clientID(record)
	if target == "" {
		return fmt.Errorf("test client has no clid in ServerQuery response")
	}
	if evidence.matchingRequests() != 0 {
		return fmt.Errorf("HTTP request arrived before the test message")
	}
	if err := query.sendTextMessage(target, evidence.url()); err != nil {
		return fmt.Errorf("query text message: %w", err)
	}
	if err := waitForHTTP(evidence, client, root); err != nil {
		return err
	}
	if err := waitForClientEvent(session, client, "TEXT_ENTER", runID); err != nil {
		return err
	}
	if err := waitForClientEvent(session, client, "TEXT_EXIT", runID); err != nil {
		return err
	}
	if evidence.matchingRequests() != 1 {
		return fmt.Errorf("expected exactly one HTTP request")
	}
	return nil
}

func run(opts options) (returnErr error) {
	if opts.runs < 1 {
		return fmt.Errorf("runs must be positive")
	}
	if (opts.serverDir == "") == (opts.serverArchive == "") {
		return fmt.Errorf("specify exactly one of server directory or server archive")
	}
	if opts.serverArchive != "" && opts.serverSHA256 == "" {
		return fmt.Errorf("server archive requires its SHA256")
	}
	beforeClients, err := snapshotClients()
	if err != nil {
		return err
	}
	defer func() {
		if err := verifyClientsUnchanged(beforeClients); returnErr == nil && err != nil {
			returnErr = err
		}
	}()
	buildDir, err := os.MkdirTemp("", "go-ts3plugin-integration-build-")
	if err != nil {
		return err
	}
	defer func() {
		if !opts.keep {
			_ = os.RemoveAll(buildDir)
		}
	}()
	untagged, tagged, err := buildPlugins(opts.repo, buildDir)
	if err != nil {
		return err
	}
	negativeOpts := opts
	negativeOpts.profileTemplate = ""
	if err := runScenario(negativeOpts, fmt.Sprintf("negative-%d", time.Now().UnixNano()), untagged, true); err != nil {
		return fmt.Errorf("negative control: %w", err)
	}
	fmt.Println("negative control passed")
	for runNumber := 0; runNumber < opts.runs; runNumber++ {
		runID := fmt.Sprintf("run-%d-%d", time.Now().UnixNano(), runNumber)
		if err := runScenario(opts, runID, tagged, false); err != nil {
			return fmt.Errorf("run %d: %w", runNumber+1, err)
		}
		fmt.Printf("run %d passed\n", runNumber+1)
	}
	return nil
}

func main() {
	var opts options
	flag.StringVar(&opts.client, "client", "/opt/teamspeak3/ts3client_runscript.sh", "TeamSpeak client launcher")
	flag.StringVar(&opts.repo, "repo", ".", "repository root")
	flag.StringVar(&opts.serverDir, "server-dir", "", "extracted TeamSpeak server directory")
	flag.StringVar(&opts.serverArchive, "server-archive", "", "TeamSpeak server tar.bz2 archive")
	flag.StringVar(&opts.serverSHA256, "server-sha256", "", "expected server archive SHA256")
	flag.StringVar(&opts.profileTemplate, "profile-template", "", "optional bootstrapped .ts3client directory")
	flag.IntVar(&opts.runs, "runs", 3, "number of fresh scenarios")
	flag.BoolVar(&opts.keep, "keep", false, "keep temporary artifacts")
	flag.Parse()
	if err := run(opts); err != nil {
		fmt.Fprintln(os.Stderr, "integration failed:", err)
		os.Exit(1)
	}
}
