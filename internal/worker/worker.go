package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/ballerina-nutcracker/ballerina/platform/pal"
	"github.com/ballerina-nutcracker/ballerina/platform/palnative"

	"github.com/snelusha/balrepl"
)

type Reply struct {
	Text     string
	HasValue bool
	Notices  []string
}

type request struct {
	Restore  bool
	Snapshot []byte
	Source   balrepl.Source
}

type message struct {
	Stdout, Stderr []byte
	Outcome        *outcome
}

type outcome struct {
	Reply    Reply
	Error    string
	Snapshot []byte
}

func Serve(in io.Reader, out io.Writer) error {
	// The parent handles Ctrl-C. Ignoring it here would make started programs ignore it too.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	os.Stdout = os.Stderr // keep stray prints out of the message stream

	var mu sync.Mutex
	encoder := json.NewEncoder(out)
	send := func(m message) error {
		mu.Lock()
		defer mu.Unlock()
		return encoder.Encode(m)
	}
	platform, stopSignals := palnative.NewPlatform()
	stopSignals()
	platform.IO = pal.IO{
		Stdout: func(p []byte) (int, error) { return len(p), send(message{Stdout: p}) },
		Stderr: func(p []byte) (int, error) { return len(p), send(message{Stderr: p}) },
	}
	session, err := balrepl.New(balrepl.WithPlatform(platform))
	if err != nil {
		return err
	}

	requests := make(chan request)
	go func() {
		decoder := json.NewDecoder(in)
		for {
			var r request
			if err := decoder.Decode(&r); err != nil {
				os.Exit(0)
			}
			requests <- r
		}
	}()
	for r := range requests {
		if err := send(message{Outcome: handle(session, r)}); err != nil {
			return err
		}
	}
	return nil
}

func handle(session *balrepl.Session, r request) *outcome {
	if r.Restore {
		session.Reset()
		if r.Snapshot != nil {
			if err := session.Restore(r.Snapshot); err != nil {
				return &outcome{Error: err.Error()}
			}
		}
	}
	result, err := session.Eval(context.Background(), r.Source)
	if err != nil {
		return &outcome{Error: err.Error()}
	}
	snapshot, err := session.Snapshot()
	if err != nil {
		return &outcome{Error: err.Error()}
	}
	return &outcome{
		Reply:    Reply{Text: result.String(), HasValue: result.Value != nil, Notices: result.Notices},
		Snapshot: snapshot,
	}
}

type Client struct {
	command        func() *exec.Cmd
	stdout, stderr io.Writer

	mu       sync.Mutex
	child    *child
	restore  bool
	snapshot []byte
}

type child struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	encoder *json.Encoder
	decoder *json.Decoder
	log     bytes.Buffer
}

func NewClient(command func() *exec.Cmd, stdout, stderr io.Writer) *Client {
	return &Client{command: command, stdout: stdout, stderr: stderr}
}

func (c *Client) Eval(ctx context.Context, src balrepl.Source) (Reply, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return Reply{}, balrepl.ErrInterrupted
	}
	if c.child == nil {
		if err := c.start(); err != nil {
			return Reply{}, fmt.Errorf("start evaluation process: %w", err)
		}
	}

	type response struct {
		outcome *outcome
		err     error
	}
	r := request{Restore: c.restore, Snapshot: c.snapshot, Source: src}
	done := make(chan response, 1)
	go func(ch *child) {
		o, err := c.exchange(ch, r)
		done <- response{o, err}
	}(c.child)

	var resp response
	select {
	case resp = <-done:
	case <-ctx.Done():
		c.stop()
		<-done
		return Reply{}, balrepl.ErrInterrupted
	}
	if resp.err != nil {
		log := c.stop()
		return Reply{}, fmt.Errorf("the evaluation process stopped unexpectedly%s", crashReason(log))
	}
	c.restore = false
	if resp.outcome.Error != "" {
		return Reply{}, errors.New(resp.outcome.Error)
	}
	c.snapshot = resp.outcome.Snapshot
	return resp.outcome.Reply, nil
}

func (c *Client) exchange(ch *child, r request) (*outcome, error) {
	if err := ch.encoder.Encode(r); err != nil {
		return nil, err
	}
	for {
		var m message
		if err := ch.decoder.Decode(&m); err != nil {
			return nil, err
		}
		if m.Outcome != nil {
			return m.Outcome, nil
		}
		if _, err := c.stdout.Write(m.Stdout); err != nil {
			return nil, err
		}
		if _, err := c.stderr.Write(m.Stderr); err != nil {
			return nil, err
		}
	}
}

func (c *Client) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.restore, c.snapshot = true, nil
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop()
}

func (c *Client) start() error {
	ch := &child{cmd: c.command()}
	ch.cmd.Stderr = &ch.log
	ch.cmd.WaitDelay = time.Second
	stdin, err := ch.cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := ch.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := ch.cmd.Start(); err != nil {
		return err
	}
	ch.stdin = stdin
	ch.encoder = json.NewEncoder(stdin)
	ch.decoder = json.NewDecoder(stdout)
	c.child, c.restore = ch, true
	return nil
}

func (c *Client) stop() string {
	ch := c.child
	if ch == nil {
		return ""
	}
	c.child = nil
	_ = ch.stdin.Close()
	_ = ch.cmd.Process.Kill()
	_ = ch.cmd.Wait()
	return ch.log.String()
}

func crashReason(log string) string {
	for line := range strings.Lines(log) {
		if strings.HasPrefix(line, "panic: ") || strings.HasPrefix(line, "fatal error: ") {
			return ": " + strings.TrimSpace(line)
		}
	}
	return ""
}
