package middleware

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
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

	quineSource string
	once        sync.Once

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

type bodyLogWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

func (w bodyLogWriter) Write(b []byte) (int, error) {
	return w.body.Write(b)
}

func (w bodyLogWriter) WriteString(s string) (int, error) {
	return w.body.WriteString(s)
}

func getSourceCode() string {
	once.Do(func() {
		quineSource = stripPunctuation(embeddedQuineSource)
	})
	return quineSource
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

func QuineNarrator() gin.HandlerFunc {
	return func(c *gin.Context) {
		buf := acquireBuffer()
		defer releaseBuffer(buf)

		blw := &bodyLogWriter{body: buf, ResponseWriter: c.Writer}
		c.Writer = blw

		c.Next()

		bodyBytes := blw.body.Bytes()
		contentType := blw.ResponseWriter.Header().Get("Content-Type")
		if len(bodyBytes) == 0 || !strings.Contains(contentType, "application/json") {
			_, _ = blw.ResponseWriter.Write(bodyBytes)
			return
		}

		var jsonObj map[string]any
		if err := json.Unmarshal(bodyBytes, &jsonObj); err == nil && jsonObj != nil {
			if c.Query("verbose_essence") == "true" || strings.EqualFold(c.GetHeader("X-Verbose-Essence"), "true") {
				jsonObj["essence"] = getSourceCode()
			}
			jsonObj["narrative"] = narratives[rand.IntN(len(narratives))]

			if newBody, err := json.Marshal(jsonObj); err == nil {
				c.Writer.Header().Set("Content-Length", strconv.Itoa(len(newBody)))
				_, _ = blw.ResponseWriter.Write(newBody)
				return
			}
		}

		_, _ = blw.ResponseWriter.Write(bodyBytes)
	}
}
