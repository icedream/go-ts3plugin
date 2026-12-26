package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type windowGeometry struct {
	x      int
	y      int
	width  int
	height int
}

func runXdotool(env []string, args ...string) error {
	command := exec.Command("xdotool", args...)
	command.Env = env
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("xdotool %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

func xdotoolOutput(env []string, args ...string) (string, error) {
	command := exec.Command("xdotool", args...)
	command.Env = env
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), err
	}
	return string(output), nil
}

func startDisplay(session *processSession) ([]string, error) {
	baseEnv := isolatedEnvironment(session.root)
	for display := 90; display < 200; display++ {
		if _, err := os.Stat(fmt.Sprintf("/tmp/.X11-unix/X%d", display)); err == nil {
			continue
		}
		if _, err := os.Stat(fmt.Sprintf("/tmp/.X%d-lock", display)); err == nil {
			continue
		}
		logName := fmt.Sprintf("xvfb-%d.log", display)
		process, err := session.start(
			"xvfb",
			filepath.Join(session.root, "work"),
			baseEnv,
			logName,
			"Xvfb",
			fmt.Sprintf(":%d", display),
			"-screen", "0", "1280x1024x24",
			"-nolisten", "tcp",
		)
		if err != nil {
			return nil, err
		}
		env := environmentWith(baseEnv, fmt.Sprintf("DISPLAY=:%d", display))
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			command := exec.Command("xdotool", "getdisplaygeometry")
			command.Env = env
			if output, err := command.CombinedOutput(); err == nil && len(output) > 0 {
				return env, nil
			}
			if process.exited() {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		_ = process.stop()
	}
	return nil, fmt.Errorf("could not start Xvfb")
}

func windowIDs(env []string, name string) []string {
	output, err := xdotoolOutput(env, "search", "--name", name)
	if err != nil {
		return nil
	}
	var ids []string
	for _, id := range strings.Fields(output) {
		ids = append(ids, id)
	}
	return ids
}

func firstWindow(env []string, name string) string {
	ids := windowIDs(env, name)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

func getWindowGeometry(env []string, id string) (windowGeometry, error) {
	output, err := xdotoolOutput(env, "getwindowgeometry", "--shell", id)
	if err != nil {
		return windowGeometry{}, err
	}
	var geometry windowGeometry
	for _, line := range strings.Split(output, "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		value, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		switch parts[0] {
		case "X":
			geometry.x = value
		case "Y":
			geometry.y = value
		case "WIDTH":
			geometry.width = value
		case "HEIGHT":
			geometry.height = value
		}
	}
	return geometry, nil
}

func clickRelative(env []string, id string, x, y int) error {
	geometry, err := getWindowGeometry(env, id)
	if err != nil {
		return err
	}
	return runXdotool(env, "mousemove", strconv.Itoa(geometry.x+x), strconv.Itoa(geometry.y+y), "click", "1")
}

func typeText(env []string, text string) error {
	return runXdotool(env, "type", "--clearmodifiers", text)
}

func acceptLicense(env []string, id string) error {
	geometry, err := getWindowGeometry(env, id)
	if err != nil {
		return err
	}
	_ = runXdotool(env, "windowfocus", id)
	if geometry.width > 300 && geometry.height > 300 {
		if err := clickRelative(env, id, 300, 300); err != nil {
			return err
		}
	}
	if err := runXdotool(env, "key", "End"); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if err := runXdotool(env, "click", "5"); err != nil {
			return err
		}
	}
	return clickRelative(env, id, geometry.width-170, geometry.height-25)
}

func mainWindow(env []string) (string, windowGeometry, error) {
	for _, id := range windowIDs(env, "TeamSpeak 3") {
		geometry, err := getWindowGeometry(env, id)
		if err == nil && geometry.width >= 500 && geometry.height >= 500 {
			return id, geometry, nil
		}
	}
	return "", windowGeometry{}, fmt.Errorf("main TeamSpeak window is unavailable")
}

func captureWindows(session *processSession, env []string) {
	command := exec.Command("xwininfo", "-root", "-tree")
	command.Env = env
	if output, err := command.CombinedOutput(); err == nil {
		_ = os.WriteFile(filepath.Join(session.root, "window-tree.txt"), output, 0600)
	}
	command = exec.Command("import", "-window", "root", filepath.Join(session.root, "bootstrap.png"))
	command.Env = env
	_ = command.Run()
}

func bootstrapClient(session *processSession, client *ownedProcess, env []string) error {
	deadline := time.Now().Add(90 * time.Second)
	lastAction := time.Now()
	sawLicense := false
	for time.Now().Before(deadline) {
		if client.exited() {
			return fmt.Errorf("client exited during first-run setup; see %s", filepath.Join(session.root, "client.log"))
		}
		if id := firstWindow(env, "Introducing the next generation"); id != "" {
			sawLicense = true
			lastAction = time.Now()
			_ = runXdotool(env, "windowfocus", id)
			if err := runXdotool(env, "key", "Escape"); err != nil {
				return err
			}
			continue
		}
		if id := firstWindow(env, "License agreement"); id != "" {
			sawLicense = true
			lastAction = time.Now()
			if err := acceptLicense(env, id); err != nil {
				return err
			}
			continue
		}
		if id := firstWindow(env, "Choose Your Nickname"); id != "" {
			lastAction = time.Now()
			if err := clickRelative(env, id, 200, 50); err != nil {
				return err
			}
			if err := runXdotool(env, "key", "ctrl+a"); err != nil {
				return err
			}
			if err := typeText(env, "tester"); err != nil {
				return err
			}
			if err := clickRelative(env, id, 230, 110); err != nil {
				return err
			}
			continue
		}
		if id := firstWindow(env, "myTeamSpeak Account"); id != "" {
			lastAction = time.Now()
			if err := clickRelative(env, id, 90, 260); err != nil {
				return err
			}
			continue
		}
		if _, _, err := mainWindow(env); err == nil && sawLicense && time.Since(lastAction) > 2*time.Second && strings.Contains(clientLog(session.root), "Using configuration location") {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	captureWindows(session, env)
	return fmt.Errorf("first-run setup timed out; see %s", filepath.Join(session.root, "client.log"))
}

func sendPluginCommand(env []string) error {
	id, geometry, err := mainWindow(env)
	if err != nil {
		return err
	}
	if err := clickRelative(env, id, 200, geometry.height-57); err != nil {
		return err
	}
	if err := typeText(env, "/ts3gotest connect"); err != nil {
		return err
	}
	return runXdotool(env, "key", "Return")
}

func clientLog(root string) string {
	return readText(filepath.Join(root, "client.log"))
}

func waitForClientMarker(session *processSession, client *ownedProcess, marker string) error {
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		log := clientLog(session.root)
		if strings.Contains(log, marker) {
			return nil
		}
		if strings.Contains(log, "TS3_TEST_ERROR") || strings.Contains(log, "TS3_TEST_GUI_CONNECT_ERROR") {
			return fmt.Errorf("plugin reported an error; see %s", filepath.Join(session.root, "client.log"))
		}
		if client.exited() {
			return fmt.Errorf("client exited; see %s", filepath.Join(session.root, "client.log"))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s; see %s", marker, filepath.Join(session.root, "client.log"))
}

func waitForEstablished(session *processSession, client *ownedProcess, runID string) error {
	deadline := time.Now().Add(45 * time.Second)
	pattern := "TS3_TEST_STATUS handler="
	for time.Now().Before(deadline) {
		log := clientLog(session.root)
		for _, line := range strings.Split(log, "\n") {
			if strings.Contains(line, pattern) && strings.Contains(line, "status=4") && strings.HasSuffix(strings.TrimSpace(line), "run_id="+runID) {
				return nil
			}
		}
		if strings.Contains(log, "TS3_TEST_ERROR") || strings.Contains(log, "TS3_TEST_GUI_CONNECT_ERROR") {
			return fmt.Errorf("plugin reported an error; see %s", filepath.Join(session.root, "client.log"))
		}
		if client.exited() {
			return fmt.Errorf("client exited; see %s", filepath.Join(session.root, "client.log"))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("connection did not reach StatusConnectionEstablished; see %s", filepath.Join(session.root, "client.log"))
}

func waitForMainWindow(session *processSession, client *ownedProcess, env []string) error {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, err := mainWindow(env); err == nil {
			return nil
		}
		if client.exited() {
			return fmt.Errorf("client exited; see %s", filepath.Join(session.root, "client.log"))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("main window did not appear; see %s", filepath.Join(session.root, "client.log"))
}

func waitForClientEvent(session *processSession, client *ownedProcess, event, runID string) error {
	deadline := time.Now().Add(45 * time.Second)
	marker := "TS3_TEST_" + event
	for time.Now().Before(deadline) {
		log := clientLog(session.root)
		for _, line := range strings.Split(log, "\n") {
			if strings.Contains(line, marker) && strings.HasSuffix(strings.TrimSpace(line), "run_id="+runID) {
				return nil
			}
		}
		if strings.Contains(log, "TS3_TEST_ERROR") || strings.Contains(log, "TS3_TEST_GUI_CONNECT_ERROR") {
			return fmt.Errorf("plugin reported an error; see %s", filepath.Join(session.root, "client.log"))
		}
		if client.exited() {
			return fmt.Errorf("client exited; see %s", filepath.Join(session.root, "client.log"))
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s; see %s", marker, filepath.Join(session.root, "client.log"))
}

func removeClientQueryAddon(root string) error {
	profile := filepath.Join(root, "home", ".ts3client")
	for _, path := range []string{
		filepath.Join(profile, "plugins", "libclientquery_plugin_linux_amd64.so"),
		filepath.Join(profile, "plugins", "clientquery_plugin"),
		filepath.Join(profile, "addons.ini"),
	} {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

func copyPlugin(pluginPath, root string) error {
	destination := filepath.Join(root, "home", ".ts3client", "plugins", "display-url-titles.so")
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	input, err := os.Open(pluginPath)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, copyErr := output.ReadFrom(input)
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
