package main

import (
	"bufio"
	"context"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// Time allowed to write a message to the peer.
	writeWait = 10 * time.Second

	// Maximum message size allowed from peer.
	maxMessageSize = 8192

	// Time allowed to read the next pong message from the peer.
	pongWait = 60 * time.Second

	// Send pings to peer with this period. Must be less than pongWait.
	pingPeriod = (pongWait * 9) / 10
)

func pumpStdin(ctx context.Context, ws *websocket.Conn, w io.Writer) {
	defer func() {
		log.Print("Closing stdin websocket")
		ws.CloseNow()
	}()
	ws.SetReadLimit(maxMessageSize)
	for {
		_, message, err := ws.Read(ctx)
		if err != nil {
			break
		}
		message = append(message, '\n')
		if _, err := w.Write(message); err != nil {
			log.Print("stdin: ", err)
			break
		}
	}
}

func pumpStdout(ctx context.Context, ws *websocket.Conn, r io.Reader, done chan struct{}) {
	s := bufio.NewScanner(r)
	for s.Scan() {
		writeCtx, cancel := context.WithTimeout(ctx, writeWait)
		err := ws.Write(writeCtx, websocket.MessageText, s.Bytes())
		cancel()
		if err != nil {
			ws.CloseNow()
			break
		}
	}
	if s.Err() != nil {
		log.Println("scan:", s.Err())
	}
	close(done)

	log.Print("Closing stdout websocket")
	ws.Close(websocket.StatusNormalClosure, "")
}

func ping(ctx context.Context, ws *websocket.Conn, done chan struct{}) {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, writeWait)
			err := ws.Ping(pingCtx)
			cancel()
			if err != nil {
				log.Println("ping:", err)
				return
			}
		case <-done:
			return
		case <-ctx.Done():
			return
		}
	}
}

var (
	// Slice of processes to close on exit. In a real high-capacity site, you'd
	// want to manage this list more carefully. But for our purposes, it's not
	// very significant.
	procsToClose []*process

	// This mutex protects the above slice if multiple callers are trying to use it.
	procsToCloseMutex sync.Mutex
)

func closeProcesses() error {
	procsToCloseMutex.Lock()
	defer procsToCloseMutex.Unlock()

	var merr multiError
	for _, p := range procsToClose {
		err := p.Wait()
		if err != nil {
			merr = append(merr, err)
		}
	}
	if len(merr) > 0 {
		return merr
	}
	return nil
}

func (p *process) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil) // HL
	if err != nil {
		log.Print("upgrade: ", err)
		return
	}

	// Clone and add to list of processes to close later.
	p = p.Clone()
	procsToCloseMutex.Lock()
	procsToClose = append(procsToClose, p)
	procsToCloseMutex.Unlock()

	defer ws.CloseNow() // HL

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err = p.Start() // HL
	if err != nil {
		log.Print("start: ", err)
		writeCtx, writeCancel := context.WithTimeout(ctx, writeWait)
		ws.Write(writeCtx, websocket.MessageText, []byte("Internal server error."))
		writeCancel()
		ws.Close(websocket.StatusInternalError, "internal server error")
		return
	}
	defer func() {
		err := p.Wait()
		if err != nil {
			log.Print("wait: ", err)
		}
	}()

	stdoutDone := make(chan struct{})
	go pumpStdout(ctx, ws, p, stdoutDone) // HL
	go ping(ctx, ws, stdoutDone)

	pumpStdin(ctx, ws, p) // HL

	<-stdoutDone
}
