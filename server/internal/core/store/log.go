package store

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"

	"calin/internal/core"
	"calin/internal/proto"
)

const readBuffer = 64 << 10

func openForAppend(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return nil, core.Storage(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666)
	return file, core.Storage(err)
}

// logSize is the length of the log in bytes; a log that does not exist is empty.
func logSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, core.Storage(err)
	}
	return info.Size(), nil
}

type lineReader struct {
	buffered *bufio.Reader
	long     []byte
}

func newLineReader(r io.Reader) *lineReader {
	return &lineReader{buffered: bufio.NewReaderSize(r, readBuffer)}
}

// next returns the next line, without its newline and valid until the following call, and whether
// a newline ended it. The error is io.EOF once nothing is left.
func (r *lineReader) next() (line []byte, whole bool, err error) {
	line, err = r.buffered.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		r.long = append(r.long[:0], line...)
		for errors.Is(err, bufio.ErrBufferFull) {
			line, err = r.buffered.ReadSlice('\n')
			r.long = append(r.long, line...)
		}
		line = r.long
	}
	switch {
	case err == nil:
		return line[:len(line)-1], true, nil
	case !errors.Is(err, io.EOF):
		return nil, false, core.Storage(err)
	case len(line) == 0:
		return nil, false, io.EOF
	default:
		return line, false, nil
	}
}

// parseLine checks that a line, without its newline, is the event expected at this point.
func (ids RepoIDs) parseLine(line []byte, sessionID string, expectedSeq uint64) (*proto.Event, error) {
	event, err := proto.Unmarshal[proto.Event](line)
	switch {
	case err != nil:
		return nil, core.CorruptLog(sessionID, fmt.Sprintf("line %d does not parse: %v", expectedSeq, err))
	case event.SessionID != sessionID:
		return nil, core.CorruptLog(sessionID,
			fmt.Sprintf("line %d belongs to session %s", expectedSeq, event.SessionID))
	case event.Seq != expectedSeq:
		return nil, core.CorruptLog(sessionID, fmt.Sprintf("expected seq %d, found %d", expectedSeq, event.Seq))
	}
	ids.event(&event)
	return &event, nil
}

// readRange reads the events in bytes start to end of a log, where start is the offset of the
// event numbered firstSeq. It ends after the first error.
func (ids RepoIDs) readRange(path, sessionID string, firstSeq uint64, start, end int64) iter.Seq2[*proto.Event, error] {
	return func(yield func(*proto.Event, error) bool) {
		if start >= end {
			return
		}
		file, err := os.Open(path)
		if err != nil {
			yield(nil, core.Storage(err))
			return
		}
		defer file.Close()
		lines := newLineReader(io.NewSectionReader(file, start, end-start))
		for seq := firstSeq; ; seq++ {
			line, _, err := lines.next()
			if err == io.EOF {
				return
			}
			var event *proto.Event
			if err == nil {
				event, err = ids.parseLine(line, sessionID, seq)
			}
			if !yield(event, err) || err != nil {
				return
			}
		}
	}
}

// foldLog gives apply the first events of a log, up to the one numbered through.
func (ids RepoIDs) foldLog(path, sessionID string, through uint64, apply func(*proto.Event)) error {
	file, err := os.Open(path)
	if err != nil {
		return core.Storage(err)
	}
	defer file.Close()
	lines := newLineReader(file)
	for read := range through {
		line, _, err := lines.next()
		if err == io.EOF {
			return core.CorruptLog(sessionID, fmt.Sprintf("it ends at event %d of %d", read, through))
		}
		if err != nil {
			return err
		}
		event, err := ids.parseLine(line, sessionID, read+1)
		if err != nil {
			return err
		}
		apply(event)
	}
	return nil
}
