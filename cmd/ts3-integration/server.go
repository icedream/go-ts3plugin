package main

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type serverInstance struct {
	process          *ownedProcess
	voicePort        int
	queryPort        int
	fileTransferPort int
	password         string
}

func readText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func freeTCPPort() (int, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func freeUDPPort() (int, error) {
	connection, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer connection.Close()
	return connection.LocalAddr().(*net.UDPAddr).Port, nil
}

func allocateServerPorts() (int, int, int, error) {
	for attempt := 0; attempt < 20; attempt++ {
		voice, err := freeUDPPort()
		if err != nil {
			return 0, 0, 0, err
		}
		query, err := freeTCPPort()
		if err != nil {
			return 0, 0, 0, err
		}
		fileTransfer, err := freeTCPPort()
		if err != nil {
			return 0, 0, 0, err
		}
		if voice != query && voice != fileTransfer && query != fileTransfer {
			return voice, query, fileTransfer, nil
		}
	}
	return 0, 0, 0, fmt.Errorf("could not allocate distinct server ports")
}

var serverPasswordPattern = regexp.MustCompile(`loginname= "serveradmin", password= "([^"]+)"`)

func startServer(session *processSession, serverDir string) (*serverInstance, error) {
	serverDir, err := filepath.Abs(serverDir)
	if err != nil {
		return nil, err
	}
	binary := filepath.Join(serverDir, "ts3server")
	if info, err := os.Stat(binary); err != nil || info.IsDir() {
		return nil, fmt.Errorf("server binary %s is unavailable", binary)
	}

	serverEnv := environmentWith(isolatedEnvironment(session.root),
		"HOME="+serverDir,
		"XDG_CONFIG_HOME="+serverDir,
		"XDG_CACHE_HOME="+serverDir,
		"XDG_DATA_HOME="+serverDir,
	)

	var lastError error
	for attempt := 0; attempt < 5; attempt++ {
		voicePort, queryPort, fileTransferPort, err := allocateServerPorts()
		if err != nil {
			return nil, err
		}
		logName := fmt.Sprintf("server-%d.log", attempt)
		process, err := session.start(
			"ts3server",
			serverDir,
			serverEnv,
			logName,
			binary,
			"license_accepted=1",
			fmt.Sprintf("default_voice_port=%d", voicePort),
			"voice_ip=127.0.0.1",
			"filetransfer_ip=127.0.0.1",
			fmt.Sprintf("filetransfer_port=%d", fileTransferPort),
			fmt.Sprintf("query_port=%d", queryPort),
			"query_ip=127.0.0.1",
			"query_protocols=raw",
		)
		if err != nil {
			return nil, err
		}

		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			log := readText(filepath.Join(session.root, logName))
			if strings.Contains(log, fmt.Sprintf("listening for query on 127.0.0.1:%d", queryPort)) && strings.Contains(log, fmt.Sprintf("listening on 127.0.0.1:%d", fileTransferPort)) {
				match := serverPasswordPattern.FindStringSubmatch(log)
				if len(match) == 2 {
					return &serverInstance{
						process:          process,
						voicePort:        voicePort,
						queryPort:        queryPort,
						fileTransferPort: fileTransferPort,
						password:         match[1],
					}, nil
				}
			}
			if process.exited() {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		lastError = fmt.Errorf("server did not become ready; see %s", filepath.Join(session.root, logName))
		_ = process.stop()
	}
	if lastError == nil {
		lastError = fmt.Errorf("server startup failed")
	}
	return nil, lastError
}

func verifySHA256(path, expected string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("SHA256 mismatch for %s: got %s, expected %s", path, actual, expected)
	}
	return nil
}

func extractServerArchive(archivePath, expectedSHA, destination string) error {
	if err := verifySHA256(archivePath, expectedSHA); err != nil {
		return err
	}
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()

	if err := os.MkdirAll(destination, 0700); err != nil {
		return err
	}
	reader := tar.NewReader(bzip2.NewReader(file))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(header.Name)
		if name == "." {
			continue
		}
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("unsafe archive path %q", header.Name)
		}
		target := filepath.Join(destination, name)
		mode := os.FileMode(header.Mode) & 0777
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, mode); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(output, reader)
			closeErr := output.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("unsupported archive entry %q", header.Name)
		}
	}
}

type queryClient struct {
	connection net.Conn
	reader     *bufio.Reader
	writer     *bufio.Writer
}

func dialQuery(address string) (*queryClient, error) {
	connection, err := net.DialTimeout("tcp4", address, 5*time.Second)
	if err != nil {
		return nil, err
	}
	client := &queryClient{
		connection: connection,
		reader:     bufio.NewReader(connection),
		writer:     bufio.NewWriter(connection),
	}
	if err := client.readGreeting(); err != nil {
		connection.Close()
		return nil, fmt.Errorf("query greeting: %w", err)
	}
	return client, nil
}

func (q *queryClient) close() {
	_ = q.connection.Close()
}

func (q *queryClient) readGreeting() error {
	for i := 0; i < 10; i++ {
		_ = q.connection.SetDeadline(time.Now().Add(10 * time.Second))
		line, err := q.reader.ReadString('\n')
		if err != nil {
			return err
		}
		line = strings.Trim(line, "\r\n")
		if strings.HasPrefix(line, "Welcome to") {
			return nil
		}
		if strings.HasPrefix(line, "error id=") {
			var code int
			if _, err := fmt.Sscanf(line, "error id=%d", &code); err != nil || code != 0 {
				return fmt.Errorf("invalid query greeting %q", line)
			}
			return nil
		}
	}
	return fmt.Errorf("invalid query greeting")
}

func (q *queryClient) readResponse() ([]string, error) {
	var lines []string
	for {
		_ = q.connection.SetDeadline(time.Now().Add(10 * time.Second))
		line, err := q.reader.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("query response after %d lines: %w", len(lines), err)
		}
		line = strings.Trim(line, "\r\n")
		lines = append(lines, line)
		if strings.HasPrefix(line, "error id=") {
			var code int
			if _, err := fmt.Sscanf(line, "error id=%d", &code); err != nil {
				return nil, fmt.Errorf("invalid query response %q", line)
			}
			if code != 0 {
				return lines, fmt.Errorf("query error: %s", line)
			}
			return lines, nil
		}
	}
}

func (q *queryClient) command(command string) ([]string, error) {
	_ = q.connection.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := q.writer.WriteString(command + "\n"); err != nil {
		return nil, err
	}
	if err := q.writer.Flush(); err != nil {
		return nil, err
	}
	return q.readResponse()
}

func escapeQuery(value string) string {
	return strings.NewReplacer(
		"\\", "\\\\",
		"/", "\\/",
		" ", "\\s",
		"|", "\\|",
	).Replace(value)
}

func connectQuery(server *serverInstance) (*queryClient, error) {
	client, err := dialQuery(fmt.Sprintf("127.0.0.1:%d", server.queryPort))
	if err != nil {
		return nil, err
	}
	if _, err := client.command("login serveradmin " + escapeQuery(server.password)); err != nil {
		client.close()
		return nil, fmt.Errorf("query login: %w", err)
	}
	if _, err := client.command(fmt.Sprintf("use port=%d", server.voicePort)); err != nil {
		client.close()
		return nil, fmt.Errorf("query virtual-server selection: %w", err)
	}
	return client, nil
}

func findClient(lines []string, nickname string) (string, bool) {
	encodedNickname := escapeQuery(nickname)
	for _, line := range lines {
		for _, record := range strings.Split(line, "|") {
			if strings.Contains(record, "client_nickname="+encodedNickname) && strings.Contains(record, "client_type=0") {
				return record, true
			}
		}
	}
	return "", false
}

func clientID(record string) string {
	for _, field := range strings.Fields(record) {
		if strings.HasPrefix(field, "clid=") {
			return strings.TrimPrefix(field, "clid=")
		}
	}
	return ""
}

func (q *queryClient) sendTextMessage(target, message string) error {
	_, err := q.command(fmt.Sprintf(
		"sendtextmessage targetmode=1 target=%s msg=%s",
		target,
		escapeQuery(message),
	))
	return err
}
