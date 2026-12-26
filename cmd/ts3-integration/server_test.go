package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestEscapeQuery(t *testing.T) {
	input := `a/b c|d\e`
	want := `a\/b\sc\|d\\e`
	if got := escapeQuery(input); got != want {
		t.Fatalf("escapeQuery(%q) = %q, want %q", input, got, want)
	}
}

func TestFindClientAndClientID(t *testing.T) {
	lines := []string{
		"clid=1 cid=1 client_nickname=serveradmin client_type=1|clid=7 cid=1 client_nickname=test\\sworld client_type=0 client_unique_identifier=abc",
	}
	record, ok := findClient(lines, "test world")
	if !ok {
		t.Fatal("expected the normal test client to be found")
	}
	if got := clientID(record); got != "7" {
		t.Fatalf("clientID() = %q, want 7", got)
	}
	if _, ok := findClient(lines, "serveradmin"); ok {
		t.Fatal("query client must not match a normal client")
	}
}

func TestQueryGreetingLineEndings(t *testing.T) {
	clientConnection, serverConnection := net.Pipe()
	defer clientConnection.Close()
	defer serverConnection.Close()
	client := &queryClient{
		connection: clientConnection,
		reader:     bufio.NewReader(clientConnection),
		writer:     bufio.NewWriter(clientConnection),
	}
	go func() {
		_, _ = serverConnection.Write([]byte("TS3\n\rWelcome to the TeamSpeak 3 ServerQuery interface\n\r"))
	}()
	if err := client.readGreeting(); err != nil {
		t.Fatalf("readGreeting() failed: %v", err)
	}
}

func TestQueryResponseLineEndings(t *testing.T) {
	clientConnection, serverConnection := net.Pipe()
	defer clientConnection.Close()
	defer serverConnection.Close()
	client := &queryClient{
		connection: clientConnection,
		reader:     bufio.NewReader(clientConnection),
		writer:     bufio.NewWriter(clientConnection),
	}
	go func() {
		_, _ = serverConnection.Write([]byte("clid=7 client_type=0\n\rerror id=0 msg=ok\n\r"))
	}()
	lines, err := client.readResponse()
	if err != nil {
		t.Fatalf("readResponse() failed: %v", err)
	}
	if len(lines) != 2 || lines[0] != "clid=7 client_type=0" || lines[1] != "error id=0 msg=ok" {
		t.Fatalf("unexpected response lines: %#v", lines)
	}
}

func TestVerifySHA256(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive")
	data := []byte("test archive")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := verifySHA256(path, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("verifySHA256() failed: %v", err)
	}
	if err := verifySHA256(path, "00"); err == nil {
		t.Fatal("verifySHA256() accepted a mismatched checksum")
	}
}
