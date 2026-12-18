// Command agy-otel-sink receives agy's OpenTelemetry logs on localhost and
// appends the usage of each model response to a JSONL file, which
// report-tokens totals. It keeps only the response time, ID, model and token
// counts: no prompts, paths or conversation IDs.
//
// agy must export logs as OTLP/HTTP JSON to this address; see the
// report-tokens README. Other OTLP signals are accepted and dropped.
package main

import (
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tianbo-Qiu/Tianbo-Qiu/collector/tokenlog"
)

func main() {
	home, _ := os.UserHomeDir()
	addr := flag.String("addr", "127.0.0.1:4319", "listen address (keep it on localhost)")
	out := flag.String("out", filepath.Join(home, ".local", "state", "agy-usage", "usage.jsonl"), "JSONL file to append to")
	flag.Parse()

	if err := os.MkdirAll(filepath.Dir(*out), 0o700); err != nil {
		log.Fatal(err)
	}
	f, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Fatal(err)
	}
	s := &sink{out: f}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/logs", s.logs)
	mux.HandleFunc("POST /v1/traces", drop)
	mux.HandleFunc("POST /v1/metrics", drop)
	log.Printf("listening on %s, writing %s", *addr, *out)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

type sink struct {
	mu  sync.Mutex
	out *os.File
}

const usageEvent = "antigravity.gen_ai.usage"

// logs handles an OTLP ExportLogsServiceRequest in JSON. A failed write
// answers 500 so the exporter retries; report-tokens drops the duplicates
// that retries can cause.
func (s *sink) logs(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		// agy defaults to protobuf; this sink only reads JSON.
		log.Printf("rejected %s body: set ANTIGRAVITY_OTEL_EXPORTER_OTLP_PROTOCOL=http/json", r.Header.Get("Content-Type"))
		http.Error(w, "only application/json is supported", http.StatusUnsupportedMediaType)
		return
	}
	var req exportLogs
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var lines []byte
	for _, rl := range req.ResourceLogs {
		for _, sl := range rl.ScopeLogs {
			for _, rec := range sl.LogRecords {
				call, ok := rec.usage()
				if !ok {
					continue
				}
				b, err := json.Marshal(call)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				lines = append(append(lines, b...), '\n')
			}
		}
	}
	if len(lines) > 0 {
		s.mu.Lock()
		_, err := s.out.Write(lines)
		s.mu.Unlock()
		if err != nil {
			log.Print(err)
			http.Error(w, "write failed", http.StatusInternalServerError)
			return
		}
	}
	ok(w)
}

func drop(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, io.LimitReader(r.Body, 32<<20))
	ok(w)
}

func ok(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte("{}"))
}

// The parts of OTLP's JSON encoding read here.
type exportLogs struct {
	ResourceLogs []struct {
		ScopeLogs []struct {
			LogRecords []logRecord `json:"logRecords"`
		} `json:"scopeLogs"`
	} `json:"resourceLogs"`
}

type logRecord struct {
	TimeUnixNano         string     `json:"timeUnixNano"`
	ObservedTimeUnixNano string     `json:"observedTimeUnixNano"`
	Attributes           []keyValue `json:"attributes"`
}

type keyValue struct {
	Key   string `json:"key"`
	Value struct {
		StringValue *string         `json:"stringValue"`
		IntValue    json.RawMessage `json:"intValue"` // a string in OTLP JSON, a number from some exporters
	} `json:"value"`
}

func (r logRecord) usage() (tokenlog.AgyCall, bool) {
	c := tokenlog.AgyCall{Usage: map[string]int64{}}
	event := ""
	for _, a := range r.Attributes {
		switch {
		case a.Key == "event.name" && a.Value.StringValue != nil:
			event = *a.Value.StringValue
		case a.Key == "gen_ai.response.id" && a.Value.StringValue != nil:
			c.ResponseID = *a.Value.StringValue
		case a.Key == "gen_ai.response.model" && a.Value.StringValue != nil:
			c.Model = *a.Value.StringValue
		case strings.HasPrefix(a.Key, "gen_ai.usage.") || strings.HasPrefix(a.Key, "antigravity.usage."):
			if n, ok := otlpInt(a.Value.IntValue); ok {
				c.Usage[a.Key] = n
			}
		}
	}
	if event != usageEvent {
		return c, false
	}
	ns := r.TimeUnixNano
	if ns == "" || ns == "0" {
		ns = r.ObservedTimeUnixNano
	}
	if n, err := strconv.ParseInt(ns, 10, 64); err == nil && n > 0 {
		c.Time = time.Unix(0, n).UTC()
	} else {
		c.Time = time.Now().UTC()
	}
	return c, true
}

func otlpInt(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	}
	var n int64
	return n, json.Unmarshal(raw, &n) == nil
}
