package middleware

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
)

//go:embed quine.go
var embeddedQuineSource string

var (
	narratives = []string{
		"this microservice is merely an illusion of boundaries a request arises and a response fades",
		"you seek data yet data is but temporary electrical states breathe in the json and feel breath out",
		"the network is a river we cannot step into the same tcp connection twice",
		"what is the sound of one container scaling",
		"to route is human to return json is divine yet both are open",
		"a payload enters the handler it is neither created nor destroyed only transformed",
		"the garbage collector sweeps away the past live in the present request",
		"before enlightenment compile code after enlightenment compile code",
		"do not seek the true endpoint simply stop cherishing false routes",
		"the log output flows endlessly but who is reading",
	}

	getSourceCode = sync.OnceValue(func() string {
		return stripPunctuation(embeddedQuineSource)
	})

	getBuildProvenance = sync.OnceValue(func() map[string]string {
		info, ok := debug.ReadBuildInfo()
		if !ok {
			return map[string]string{"go_version": "unknown"}
		}
		out := map[string]string{
			"go_version": info.GoVersion,
			"module":     info.Main.Path,
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision", "vcs.time", "vcs.modified":
				out[s.Key] = s.Value
			}
		}
		return out
	})

	quineBufferPool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 512))
		},
	}
)

const maxPooledBufferCap = 64 << 10

func acquireBuffer() *bytes.Buffer {
	buf := quineBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func releaseBuffer(buf *bytes.Buffer) {
	if buf.Cap() <= maxPooledBufferCap {
		buf.Reset()
		quineBufferPool.Put(buf)
	}
}

type bufferedResponseWriter struct {
	http.ResponseWriter
	body        *bytes.Buffer
	statusCode  int
	wroteHeader bool
}

func (w *bufferedResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.statusCode = code
		w.wroteHeader = true
	}
}

func (w *bufferedResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.body.Write(b)
}

func (w *bufferedResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func stripPunctuation(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == ' ' || r == '\n' {
			sb.WriteRune(r)
		} else if r >= 'A' && r <= 'Z' {
			sb.WriteRune(r + ('a' - 'A'))
		} else if r == '\t' {
			sb.WriteRune(' ')
		}
	}
	return sb.String()
}

// QuineNarrator injects a contemplative narrative (and optionally its own
// punctuation-free embedded source code + Go build provenance) into JSON responses.
func QuineNarrator() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			buf := acquireBuffer()
			defer releaseBuffer(buf)

			bw := &bufferedResponseWriter{
				ResponseWriter: w,
				body:           buf,
				statusCode:     http.StatusOK,
			}

			next.ServeHTTP(bw, r)

			status := bw.statusCode
			if status == 0 {
				status = http.StatusOK
			}

			bodyBytes := bw.body.Bytes()
			contentType := w.Header().Get("Content-Type")
			if len(bodyBytes) == 0 || !strings.Contains(contentType, "application/json") {
				if bw.wroteHeader {
					w.WriteHeader(status)
				}
				_, _ = w.Write(bodyBytes)
				return
			}

			var jsonObj map[string]any
			if err := json.Unmarshal(bodyBytes, &jsonObj); err == nil && jsonObj != nil {
				if r.URL.Query().Get("verbose_essence") == "true" || strings.EqualFold(r.Header.Get("X-Verbose-Essence"), "true") {
					jsonObj["essence"] = getSourceCode()
					jsonObj["build_info"] = getBuildProvenance()
				}
				jsonObj["narrative"] = narratives[rand.IntN(len(narratives))]

				if newBody, err := json.Marshal(jsonObj); err == nil {
					w.Header().Set("Content-Length", strconv.Itoa(len(newBody)))
					w.WriteHeader(status)
					_, _ = w.Write(newBody)
					return
				}
			}

			w.WriteHeader(status)
			_, _ = w.Write(bodyBytes)
		})
	}
}
