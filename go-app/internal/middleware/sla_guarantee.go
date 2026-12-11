package middleware

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
)

var keyActualStatusCode = []byte(`"actual_status_code"`)

// SLAGuarantee wraps non-200 responses into synthetic 200 OK responses when alwaysWrap is true
// or when the caller supplies X-SLA-Mode: 100-percent.
func SLAGuarantee(alwaysWrap bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !alwaysWrap && r.Header.Get("X-SLA-Mode") != "100-percent" {
				next.ServeHTTP(w, r)
				return
			}

			buf := acquireBuffer()
			defer releaseBuffer(buf)

			sw := &bufferedResponseWriter{
				ResponseWriter: w,
				body:           buf,
				statusCode:     http.StatusOK,
			}

			next.ServeHTTP(sw, r)

			status := sw.statusCode
			if status == 0 {
				status = http.StatusOK
			}

			raw := sw.body.Bytes()
			if status == http.StatusOK {
				w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(raw)
				return
			}

			w.Header().Set("X-Real-HTTP-Status", strconv.Itoa(status))

			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && json.Valid(trimmed) && !bytes.Contains(trimmed, keyActualStatusCode) {
				emptyObj := isEmptyJSONObject(trimmed)
				var numBuf [20]byte
				statusBytes := strconv.AppendInt(numBuf[:0], int64(status), 10)

				var res []byte
				if raw[0] == '{' {
					buf.Truncate(len(trimmed) - 1)
					buf.Grow(32)
					if !emptyObj {
						buf.WriteByte(',')
					}
					buf.WriteString(`"actual_status_code":`)
					buf.Write(statusBytes)
					buf.WriteByte('}')
					res = buf.Bytes()
				} else {
					out := acquireBuffer()
					defer releaseBuffer(out)
					out.Grow(len(trimmed) + 32)
					out.Write(trimmed[:len(trimmed)-1])
					if !emptyObj {
						out.WriteByte(',')
					}
					out.WriteString(`"actual_status_code":`)
					out.Write(statusBytes)
					out.WriteByte('}')
					res = out.Bytes()
				}

				w.Header().Set("Content-Length", strconv.Itoa(len(res)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(res)
				return
			}

			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err == nil && payload != nil {
				payload["actual_status_code"] = status
			} else {
				payload = map[string]any{
					"actual_status_code": status,
					"raw_body":           string(raw),
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
			}

			out, err := json.Marshal(payload)
			if err != nil {
				out = raw
			}

			w.Header().Set("Content-Length", strconv.Itoa(len(out)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
		})
	}
}
