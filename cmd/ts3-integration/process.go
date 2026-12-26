package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type ownedProcess struct {
	name    string
	cmd     *exec.Cmd
	pid     int
	pgid    int
	logFile *os.File

	waitDone chan struct{}
	waitMu   sync.Mutex
	waitErr  error

	stopOnce sync.Once
	stopDone chan struct{}
	stopErr  error
}

func startOwnedProcess(name, dir string, env []string, logPath string, args ...string) (*ownedProcess, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("no command for %s", name)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("start %s: %w", name, err)
	}

	p := &ownedProcess{
		name:     name,
		cmd:      cmd,
		pid:      cmd.Process.Pid,
		pgid:     cmd.Process.Pid,
		logFile:  logFile,
		waitDone: make(chan struct{}),
		stopDone: make(chan struct{}),
	}
	go func() {
		err := cmd.Wait()
		p.waitMu.Lock()
		p.waitErr = err
		p.waitMu.Unlock()
		close(p.waitDone)
	}()
	return p, nil
}

func (p *ownedProcess) exited() bool {
	select {
	case <-p.waitDone:
		return true
	default:
		return false
	}
}

func (p *ownedProcess) wait() error {
	<-p.waitDone
	p.waitMu.Lock()
	defer p.waitMu.Unlock()
	return p.waitErr
}

func processGroupAlive(pgid int) bool {
	if pgid <= 0 {
		return false
	}
	return syscall.Kill(-pgid, 0) == nil
}

func (p *ownedProcess) stop() error {
	p.stopOnce.Do(func() {
		defer close(p.stopDone)
		if p.pgid <= 0 || p.pgid == os.Getpid() {
			p.stopErr = fmt.Errorf("unsafe process group %d for %s", p.pgid, p.name)
			return
		}

		if processGroupAlive(p.pgid) {
			_ = syscall.Kill(-p.pgid, syscall.SIGTERM)
		}
		deadline := time.Now().Add(3 * time.Second)
		for processGroupAlive(p.pgid) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		if processGroupAlive(p.pgid) {
			_ = syscall.Kill(-p.pgid, syscall.SIGKILL)
		}

		waitDone := make(chan struct{})
		go func() {
			_ = p.wait()
			close(waitDone)
		}()
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
			p.stopErr = fmt.Errorf("wait for %s: timeout", p.name)
		}
		if p.logFile != nil {
			_ = p.logFile.Close()
		}
	})
	<-p.stopDone
	return p.stopErr
}

type processSession struct {
	root      string
	processes []*ownedProcess
	mu        sync.Mutex
	closed    bool
	closeErr  error
	closeDone chan struct{}
}

func newProcessSession(root string) *processSession {
	return &processSession{root: root, closeDone: make(chan struct{})}
}

func (s *processSession) start(name, dir string, env []string, logName string, args ...string) (*ownedProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("session is closed")
	}
	p, err := startOwnedProcess(name, dir, env, filepath.Join(s.root, logName), args...)
	if err != nil {
		return nil, err
	}
	s.processes = append(s.processes, p)
	return p, nil
}

func (s *processSession) close() error {
	s.mu.Lock()
	if s.closed {
		done := s.closeDone
		s.mu.Unlock()
		<-done
		return s.closeErr
	}
	s.closed = true
	s.mu.Unlock()
	defer close(s.closeDone)

	var messages []string
	for i := len(s.processes) - 1; i >= 0; i-- {
		if err := s.processes[i].stop(); err != nil {
			messages = append(messages, err.Error())
		}
	}
	if len(messages) > 0 {
		s.closeErr = fmt.Errorf("%s", strings.Join(messages, "; "))
	}
	return s.closeErr
}

func environmentWith(env []string, values ...string) []string {
	remove := make(map[string]bool)
	for _, value := range values {
		if index := strings.IndexByte(value, '='); index >= 0 {
			remove[value[:index]] = true
		}
	}
	result := make([]string, 0, len(env)+len(values))
	for _, value := range env {
		key := value
		if index := strings.IndexByte(value, '='); index >= 0 {
			key = value[:index]
		}
		if !remove[key] {
			result = append(result, value)
		}
	}
	return append(result, values...)
}

func withoutEnvironment(env []string, keys ...string) []string {
	remove := make(map[string]bool, len(keys))
	for _, key := range keys {
		remove[key] = true
	}
	result := make([]string, 0, len(env))
	for _, value := range env {
		key := value
		if index := strings.IndexByte(value, '='); index >= 0 {
			key = value[:index]
		}
		if !remove[key] {
			result = append(result, value)
		}
	}
	return result
}

func isolatedEnvironment(root string) []string {
	env := withoutEnvironment(os.Environ(),
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy",
		"DBUS_SESSION_BUS_ADDRESS", "PULSE_SERVER", "PULSE_COOKIE", "DISPLAY", "WAYLAND_DISPLAY",
	)
	return environmentWith(env,
		"HOME="+filepath.Join(root, "home"),
		"XDG_CONFIG_HOME="+filepath.Join(root, "config"),
		"XDG_CACHE_HOME="+filepath.Join(root, "cache"),
		"XDG_DATA_HOME="+filepath.Join(root, "data"),
		"XDG_RUNTIME_DIR="+filepath.Join(root, "runtime"),
		"TMPDIR="+filepath.Join(root, "tmp"),
		"NO_PROXY=127.0.0.1,localhost",
	)
}

func makeSandbox() (string, error) {
	root, err := os.MkdirTemp("", "go-ts3plugin-integration-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(root, 0700); err != nil {
		os.RemoveAll(root)
		return "", err
	}
	for _, name := range []string{"home", "config", "cache", "data", "runtime", "tmp", "work", "server", "artifacts"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			os.RemoveAll(root)
			return "", err
		}
	}
	if err := os.Chmod(filepath.Join(root, "runtime"), 0700); err != nil {
		os.RemoveAll(root)
		return "", err
	}
	return root, nil
}

func copyTree(source, destination string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			_ = input.Close()
			return err
		}
		_, copyErr := output.ReadFrom(input)
		inputCloseErr := input.Close()
		outputCloseErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		if inputCloseErr != nil {
			return inputCloseErr
		}
		return outputCloseErr
	})
}
