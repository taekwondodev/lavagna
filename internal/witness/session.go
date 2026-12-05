package witness

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"time"
)

const (
	maxHeader = 64 << 10

	maxLine = 16 << 20
	poll    = 100 * time.Millisecond
	idle    = 30 * time.Minute
)

var errHeader = errors.New("unrecognized session header")

type Format string

const (
	PiSession        Format = "pi"
	ClaudeTranscript Format = "claude"
	HermesEvents     Format = "hermes"
)

type End int

const (
	Stopped End = iota
	Unread
	UnreadAborted
	Answered
	Aborted
	Unwitnessed
)

type Session struct {
	Path   string
	Format Format
	Offset int64
}

func Open(path string, format Format) (Session, error) {
	flag := os.O_RDONLY
	if format == HermesEvents {
		flag |= os.O_CREATE
	}
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return Session{}, err
	}
	defer f.Close()
	if format == PiSession {
		first, err := bufio.NewReader(io.LimitReader(f, maxHeader)).ReadBytes('\n')
		if err != nil || !header(first) {
			return Session{}, errHeader
		}
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return Session{}, err
	}
	offset := int64(0)
	if size > 0 {
		// Scan from the tail in growing chunks (4 KiB -> 1 MiB) so normal
		// transcripts ending in '\n' avoid allocating and reading 1 MiB.
		found := false
		for chunk := int64(4 << 10); ; chunk *= 4 {
			n := min(size, min(chunk, 1<<20))
			tail := make([]byte, n)
			if _, err := f.ReadAt(tail, size-n); err != nil {
				return Session{}, err
			}
			if i := bytes.LastIndexByte(tail, '\n'); i >= 0 {
				offset = size - n + int64(i) + 1
				found = true
				break
			}
			if n >= size || n >= 1<<20 {
				break
			}
		}
		if !found && size > 1<<20 {
			offset = size
		}
	}
	return Session{Path: path, Format: format, Offset: offset}, nil
}

func (s Session) Follow(submission string, stop <-chan struct{}, read func()) End {
	var r reader
	switch s.Format {
	case PiSession:
		r = newPi(submission)
	case ClaudeTranscript:
		r = newClaude(submission)
	case HermesEvents:
		r = newHermes(submission)
	default:
		return Unwitnessed
	}
	return s.follow(r, poll, idle, stop, read)
}

func (s Session) follow(w reader, poll, idle time.Duration, stop <-chan struct{}, read func()) End {
	f, err := os.Open(s.Path)
	if err != nil {
		return Unwitnessed
	}
	defer f.Close()
	pos := s.Offset
	var partial []byte
	buf := make([]byte, 64<<10)
	quiet := time.Now()
	timer := time.NewTimer(poll)
	defer timer.Stop()
	if !timer.Stop() {
		<-timer.C
	}
	for {
		n, err := f.ReadAt(buf, pos)
		if err != nil && err != io.EOF {
			return Unwitnessed
		}
		if n > 0 {
			pos += int64(n)
			quiet = time.Now()
			partial = append(partial, buf[:n]...)
			if len(partial) > maxLine && bytes.IndexByte(partial, '\n') < 0 {
				return Unwitnessed
			}
			for {
				i := bytes.IndexByte(partial, '\n')
				if i < 0 {
					break
				}
				line := partial[:i]
				partial = partial[i+1:]
				switch w.entry(line) {
				case watching:
				case received:
					read()
				case unread:
					return Unread
				case unreadAborted:
					return UnreadAborted
				case answered:
					return Answered
				case aborted:
					return Aborted
				case unrecognized:
					return Unwitnessed
				}
			}
			if len(partial) == 0 {
				partial = nil
			}
			continue
		}
		info, err := f.Stat()
		if err != nil || info.Size() < pos {
			return Unwitnessed
		}
		if named, err := os.Stat(s.Path); err != nil || !os.SameFile(info, named) {
			return Unwitnessed
		}
		if time.Since(quiet) >= idle {
			return Unwitnessed
		}
		timer.Reset(poll)
		select {
		case <-stop:
			return Stopped
		case <-timer.C:
		}
	}
}
