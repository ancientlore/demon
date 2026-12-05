package main

import (
	"bufio"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	s := bufio.NewScanner(os.Stdin)
	for s.Scan() {
		line := s.Text()
		if line == "exit" {
			fmt.Println("bye")
			os.Exit(0)
		}
		fmt.Println("echo:", line)
	}
	os.Exit(0)
}

func TestServeHTTPWebSocket(t *testing.T) {
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")

	p := &process{
		Title:     "helper",
		Command:   []string{os.Args[0], "-test.run=TestHelperProcess"},
		ExitInput: "exit",
	}

	srv := httptest.NewServer(p)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageText, []byte("hello world")); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if typ != websocket.MessageText || string(data) != "echo: hello world" {
		t.Fatalf("unexpected message: type=%v data=%q", typ, string(data))
	}

	if err := conn.Write(ctx, websocket.MessageText, []byte("exit")); err != nil {
		t.Fatalf("write exit: %v", err)
	}
	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("read bye: %v", err)
	}
	if string(data) != "bye" {
		t.Fatalf("expected %q, got %q", "bye", string(data))
	}

	// Next read should observe clean normal closure from server.
	_, _, err = conn.Read(ctx)
	if status := websocket.CloseStatus(err); status != websocket.StatusNormalClosure {
		t.Fatalf("expected StatusNormalClosure, got status=%v err=%v", status, err)
	}
}

func TestServeHTTPStartFailure(t *testing.T) {
	p := &process{
		Title:   "missing",
		Command: []string{"/nonexistent-binary-for-demon-test"},
	}

	srv := httptest.NewServer(p)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()

	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read error message: %v", err)
	}
	if string(data) != "Internal server error." {
		t.Fatalf("expected %q, got %q", "Internal server error.", string(data))
	}

	_, _, err = conn.Read(ctx)
	if status := websocket.CloseStatus(err); status != websocket.StatusInternalError {
		t.Fatalf("expected StatusInternalError, got status=%v err=%v", status, err)
	}
}
