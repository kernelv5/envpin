//go:build windows

package service

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

// RunFunc is the server body run under the service control manager. stdout and
// stderr are where the server writes its banner/credentials and its log.
type RunFunc func(ctx context.Context, stdout, stderr io.Writer) error

// IsService reports whether this process was started by the Windows service control manager.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// stopTimeout bounds how long a Stop request waits for in-flight requests to finish
// (the SCM gives a service roughly 30 s).
const stopTimeout = 20 * time.Second

// eventLogger is the part of *eventlog.Log the handler uses (nil-safe wrapper below).
type eventLogger interface {
	Info(eid uint32, msg string) error
	Warning(eid uint32, msg string) error
	Error(eid uint32, msg string) error
}

type nopLog struct{}

func (nopLog) Info(uint32, string) error    { return nil }
func (nopLog) Warning(uint32, string) error { return nil }
func (nopLog) Error(uint32, string) error   { return nil }

// Event IDs written to the Application log under the source "envpin".
const (
	evStarted = 1
	evStopped = 2
	evFailed  = 3
	evWarning = 4
)

// RunService runs run under the service control manager until it is told to stop.
// Stop and Shutdown requests cancel the context passed to run. The server's stdout
// (which carries the one-time first-run admin credentials) is discarded: they are in
// <data dir>\admin-token.txt. stderr lines that are warnings or panics go to the
// Windows event log; per-request access lines are dropped.
func RunService(name string, run RunFunc) error {
	var lg eventLogger = nopLog{}
	if l, err := eventlog.Open(name); err == nil {
		defer l.Close()
		lg = l
	}
	h := &handler{run: run, log: lg, stopTimeout: stopTimeout}
	if err := svc.Run(name, h); err != nil {
		return err
	}
	return h.err
}

type handler struct {
	run         RunFunc
	log         eventLogger
	stopTimeout time.Duration
	err         error // set when run failed
}

// Execute implements svc.Handler.
func (h *handler) Execute(args []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- h.run(ctx, io.Discard, &eventWriter{log: h.log})
	}()
	status <- svc.Status{State: svc.Running, Accepts: accepted}
	_ = h.log.Info(evStarted, "ep server started")

	for {
		select {
		case err := <-done:
			// The server ended by itself (bad config, wrong password, port in use...).
			status <- svc.Status{State: svc.StopPending}
			if err != nil {
				h.err = err
				_ = h.log.Error(evFailed, "ep server stopped: "+err.Error())
				return true, 1
			}
			_ = h.log.Info(evStopped, "ep server stopped")
			return false, 0
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case err := <-done:
					if err != nil {
						h.err = err
						_ = h.log.Error(evFailed, "ep server stopped with an error: "+err.Error())
						return true, 1
					}
				case <-time.After(h.stopTimeout):
					_ = h.log.Warning(evWarning, "ep server did not stop in time; exiting")
				}
				_ = h.log.Info(evStopped, "ep server stopped")
				return false, 0
			}
		}
	}
}

// eventWriter turns the server's stderr into event log entries: only lines that
// are warnings or panics are kept.
type eventWriter struct {
	log eventLogger
	mu  sync.Mutex
	buf []byte
}

func (w *eventWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		if keepLogLine(line) {
			_ = w.log.Warning(evWarning, line)
		}
	}
	if len(w.buf) > 64<<10 {
		w.buf = nil // never grow without bound on a line that does not end
	}
	return len(p), nil
}

func keepLogLine(line string) bool {
	return strings.HasPrefix(line, "warning:") || strings.HasPrefix(line, "server:") ||
		strings.Contains(line, " panic in handler")
}
