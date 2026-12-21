// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

//go:embed index.html
var page string

type Request struct {
	Action    string    `json:"action"`
	Directory Directory `json:"directory"`
}

func (m *Manager) rpc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	var q Request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Invalid request", 400)
		return
	}
	var result any
	var err error
	switch q.Action {
	case "ui":
		result = map[string]string{"html": page}
	case "save":
		err = m.save(q.Directory)
		if err == nil {
			result = m.snapshot(false)
		}
	case "list", "refresh":
		result = m.snapshot(q.Action == "refresh")
	case "discover":
		select {
		case m.scan <- struct{}{}:
			defer func() { <-m.scan }()
			var found []Device
			found, err = discover(r.Context())
			if err == nil {
				m.names.mu.Lock()
				m.names.update(found)
				m.names.mu.Unlock()
			}
			result = found
		default:
			err = errors.New("Discovery in progress")
		}
	default:
		http.Error(w, "Unknown action", 400)
		return
	}
	if err != nil {
		result = map[string]string{"error": err.Error()}
	}
	_ = json.NewEncoder(w).Encode(result)
}
func serve(state, socket string) error {
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(state, "manager.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	m, err := openManager(filepath.Join(state, "directory.sqlite"))
	if err != nil {
		return err
	}
	defer m.db.Close()
	if err = os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer l.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /rpc", m.rpc)
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, `{"connected":true}`) })
	srv := &http.Server{Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	return srv.Serve(l)
}
func run() error {
	state, dir := os.Getenv("BLIKVM_EXTENSION_STATE"), os.Getenv("BLIKVM_EXTENSION_RUN")
	if !filepath.IsAbs(state) || !filepath.IsAbs(dir) || len(os.Args) != 2 {
		return errors.New("App Center action and absolute state/runtime paths required")
	}
	socket := filepath.Join(dir, "manager.sock")
	switch os.Args[1] {
	case "serve":
		return serve(state, socket)
	case "status":
		client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}}
		resp, err := client.Get("http://localhost/status")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return errors.New("service unavailable")
		}
		_, err = io.Copy(os.Stdout, io.LimitReader(resp.Body, 128))
		return err
	case "connect", "disconnect", "config":
		fmt.Println(`{"connected":false}`)
		return nil
	}
	return errors.New("unknown action")
}
func main() {
	syscall.Umask(0077)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
