package tokenlog

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ReadAgyDB is the one-time import of agy calls made before its OpenTelemetry
// export was switched on. agy keeps each conversation in a SQLite file
// (~/.gemini/antigravity-cli/conversations/<id>.db) whose steps table holds a
// protobuf "metadata" blob per step. agy publishes no schema for it; the field
// numbers below were matched against agy's own --output-format json report:
//
//	metadata  1: step time {1: seconds, 2: nanos}
//	          9: usage of the model call that made the step
//	usage     2: input (uncached)    3: output, thinking included
//	          5: cache read          7: response ID
//	          9: thinking
//
// Because nothing promises those numbers, the import checks every record and
// fails rather than guess, and it is meant to run once, not daily.
// Each database is copied (with its write-ahead log) to a temporary folder and
// read there with the sqlite3 command, so agy's own files are never opened.

// AgyDBCall is one model call as read from a conversation database.
type AgyDBCall struct {
	Time       time.Time
	ResponseID string
	Input      int64 // uncached
	Output     int64 // thinking included
	CacheRead  int64
	Thinking   int64
}

// Call converts r to the sink's form, so both sources total the same way.
func (r AgyDBCall) Call() AgyCall {
	in := r.Input
	if AgyInputIncludesCache {
		in += r.CacheRead
	}
	return AgyCall{Time: r.Time, ResponseID: r.ResponseID, Usage: map[string]int64{
		agyInput: in, agyOutput: r.Output, agyCacheRead: r.CacheRead, agyThinking: r.Thinking,
	}}
}

// ReadAgyDB reads every conversation database in dir.
func ReadAgyDB(dir string) ([]AgyDBCall, error) {
	dbs, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "agy-db-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var calls []AgyDBCall
	for _, db := range dbs {
		out, err := querySnapshot(db, tmp, "select hex(metadata) from steps where metadata is not null")
		if err != nil {
			return nil, fmt.Errorf("agy: reading %s: %w", filepath.Base(db), err)
		}
		for _, line := range bytes.Split(bytes.TrimSpace(out), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			blob, err := hex.DecodeString(string(line))
			if err != nil {
				return nil, err
			}
			c, ok, err := parseAgyStep(blob)
			if err != nil {
				return nil, fmt.Errorf("agy: %s: %w", filepath.Base(db), err)
			}
			if ok {
				calls = append(calls, c)
			}
		}
	}
	if len(dbs) > 0 && len(calls) == 0 {
		return nil, errors.New("agy: conversations exist but no usage was found in them; the database format may have changed")
	}
	return calls, nil
}

// querySnapshot copies db and its -wal file into dir and runs query on the
// copy, which SQLite opens normally and brings up to date from the log.
func querySnapshot(db, dir, query string) ([]byte, error) {
	copy := filepath.Join(dir, filepath.Base(db))
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(db + suffix)
		if errors.Is(err, fs.ErrNotExist) && suffix != "" {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(copy+suffix, data, 0o600); err != nil {
			return nil, err
		}
	}
	defer os.Remove(copy)
	defer os.Remove(copy + "-wal")
	defer os.Remove(copy + "-shm")
	var stderr bytes.Buffer
	cmd := exec.Command("sqlite3", copy, query)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

// parseAgyStep reads one step's metadata. ok is false for steps that made no
// model call.
func parseAgyStep(b []byte) (c AgyDBCall, ok bool, err error) {
	fields, err := protoFields(b)
	if err != nil {
		return c, false, err
	}
	var usage []byte
	for _, f := range fields {
		switch {
		case f.num == 1 && f.bytes != nil:
			ts, err := protoFields(f.bytes)
			if err != nil {
				return c, false, err
			}
			var sec, nsec uint64
			for _, t := range ts {
				switch t.num {
				case 1:
					sec = t.varint
				case 2:
					nsec = t.varint
				}
			}
			c.Time = time.Unix(int64(sec), int64(nsec))
		case f.num == 9 && f.bytes != nil:
			usage = f.bytes
		}
	}
	if usage == nil {
		return c, false, nil
	}
	uf, err := protoFields(usage)
	if err != nil {
		return c, false, err
	}
	for _, f := range uf {
		switch f.num {
		case 2:
			c.Input = int64(f.varint)
		case 3:
			c.Output = int64(f.varint)
		case 5:
			c.CacheRead = int64(f.varint)
		case 7:
			c.ResponseID = string(f.bytes)
		case 9:
			c.Thinking = int64(f.varint)
		}
	}
	switch {
	case c.ResponseID == "":
		return c, false, errors.New("usage without a response ID; the format may have changed")
	case c.Time.Year() < 2024 || c.Time.After(time.Now().Add(24*time.Hour)):
		return c, false, fmt.Errorf("response %s has an implausible time %v; the format may have changed", c.ResponseID, c.Time)
	case c.Thinking > c.Output:
		return c, false, fmt.Errorf("response %s has more thinking than output tokens; the format may have changed", c.ResponseID)
	}
	return c, true, nil
}

type protoField struct {
	num    uint64
	varint uint64
	bytes  []byte // set for length-delimited fields
}

// protoFields splits a protobuf message into its top-level fields.
func protoFields(b []byte) ([]protoField, error) {
	var out []protoField
	for i := 0; i < len(b); {
		key, n := binary.Uvarint(b[i:])
		if n <= 0 {
			return nil, errors.New("bad protobuf key")
		}
		i += n
		f := protoField{num: key >> 3}
		switch key & 7 {
		case 0:
			v, n := binary.Uvarint(b[i:])
			if n <= 0 {
				return nil, errors.New("bad protobuf varint")
			}
			f.varint, i = v, i+n
		case 1:
			i += 8
		case 2:
			l, n := binary.Uvarint(b[i:])
			if n <= 0 || i+n+int(l) > len(b) {
				return nil, errors.New("bad protobuf length")
			}
			i += n
			f.bytes, i = b[i:i+int(l)], i+int(l)
		case 5:
			i += 4
		default:
			return nil, fmt.Errorf("unsupported protobuf wire type %d", key&7)
		}
		if i > len(b) {
			return nil, errors.New("truncated protobuf")
		}
		out = append(out, f)
	}
	return out, nil
}
