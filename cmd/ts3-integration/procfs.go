package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func processStartTime(pid int) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", err
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return "", fmt.Errorf("invalid stat for pid %d", pid)
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return "", fmt.Errorf("invalid stat for pid %d", pid)
	}
	return fields[19], nil
}

func snapshotClients() (map[int]string, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	clients := make(map[int]string)
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		executable, err := os.Readlink(filepath.Join("/proc", entry.Name(), "exe"))
		if err != nil {
			continue
		}
		name := filepath.Base(executable)
		if name != "ts3client_linux_amd64" && name != "TeamSpeak" {
			continue
		}
		startTime, err := processStartTime(pid)
		if err != nil {
			return nil, err
		}
		clients[pid] = startTime
	}
	return clients, nil
}

func verifyClientsUnchanged(before map[int]string) error {
	for pid, startTime := range before {
		current, err := processStartTime(pid)
		if err != nil {
			return fmt.Errorf("pre-existing TeamSpeak client %d exited", pid)
		}
		if current != startTime {
			return fmt.Errorf("pre-existing TeamSpeak client %d was replaced", pid)
		}
	}
	return nil
}
