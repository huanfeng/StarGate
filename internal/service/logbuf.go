package service

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"time"
)

// LogBuf is a bounded line buffer implementing io.Writer with live subscribers.
type LogBuf struct {
	mu    sync.Mutex
	lines []string
	max   int
	part  bytes.Buffer
	subs  map[int]chan string
	next  int
	tee   io.Writer
	sink  func(line string) bool // consumes a line (e.g. access log); true = handled
}

// SetSink diverts matching lines (Xray access-log records) away from the log.
func (l *LogBuf) SetSink(f func(string) bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sink = f
}

// Clear drops the buffered lines.
func (l *LogBuf) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = nil
}

// Tee copies every line to w as well (e.g. a log file in client mode).
func (l *LogBuf) Tee(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tee = w
}

func NewLogBuf(max int) *LogBuf { return &LogBuf{max: max, subs: map[int]chan string{}} }

func (l *LogBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.part.Write(p)
	for {
		i := bytes.IndexByte(l.part.Bytes(), '\n')
		if i < 0 {
			break
		}
		line := string(l.part.Next(i + 1))
		line = strings.TrimSuffix(line[:len(line)-1], "\r")
		if l.sink != nil && l.sink(line) {
			continue
		}
		l.add(line)
	}
	return len(p), nil
}

func (l *LogBuf) add(line string) {
	if l.tee != nil {
		_, _ = io.WriteString(l.tee, time.Now().Format("2006-01-02 ")+line+"\n")
	}
	l.lines = append(l.lines, line)
	if len(l.lines) > l.max {
		l.lines = l.lines[len(l.lines)-l.max:]
	}
	for _, c := range l.subs {
		select {
		case c <- line:
		default: // slow consumer: drop
		}
	}
}

// Logf records a StarGate event line with a timestamp.
func (l *LogBuf) Logf(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.add(time.Now().Format("15:04:05") + " [stargate] " + line)
}

func (l *LogBuf) Tail(n int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 || n > len(l.lines) {
		n = len(l.lines)
	}
	return append([]string{}, l.lines[len(l.lines)-n:]...)
}

func (l *LogBuf) Subscribe() (<-chan string, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := l.next
	l.next++
	c := make(chan string, 64)
	l.subs[id] = c
	return c, func() {
		l.mu.Lock()
		delete(l.subs, id)
		l.mu.Unlock()
	}
}
