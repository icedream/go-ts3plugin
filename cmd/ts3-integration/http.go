package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type httpEvidence struct {
	server   *http.Server
	listener net.Listener
	runID    string

	mu       sync.Mutex
	requests []string
}

func startHTTPEvidence(runID string) (*httpEvidence, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	evidence := &httpEvidence{listener: listener, runID: runID}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		evidence.mu.Lock()
		evidence.requests = append(evidence.requests, request.Method+" "+request.URL.Path)
		evidence.mu.Unlock()
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(writer, "<html><head><title>Integration title</title></head><body>ok</body></html>")
	})
	evidence.server = &http.Server{Handler: mux}
	go func() {
		_ = evidence.server.Serve(listener)
	}()
	return evidence, nil
}

func (e *httpEvidence) url() string {
	return fmt.Sprintf("http://%s/%s", e.listener.Addr().String(), e.runID)
}

func (e *httpEvidence) matchingRequests() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	count := 0
	for _, request := range e.requests {
		if strings.HasPrefix(request, "GET ") && strings.Contains(request, e.runID) {
			count++
		}
	}
	return count
}

func (e *httpEvidence) close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := e.server.Shutdown(ctx); err != nil {
		_ = e.server.Close()
		return err
	}
	return nil
}
