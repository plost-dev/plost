package plost

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

const apiGzipMinBytes = 1024

var apiGzipPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	},
}

func wantsAPIGzip(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") || p == "/api/changes" || strings.HasPrefix(p, "/api/backup/local/") || strings.HasPrefix(p, "/api/backup/download/") {
		return false
	}
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

func compressibleAPIType(contentType string) bool {
	if contentType == "" {
		return true
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch ct {
	case "text/event-stream", "application/octet-stream", "application/zip":
		return false
	}
	return !strings.HasPrefix(ct, "image/") && !strings.HasPrefix(ct, "video/")
}

type gzipResponseWriter struct {
	w          http.ResponseWriter
	gw         *gzip.Writer
	buf        []byte
	status     int
	wroteCode  bool
	decided    bool
	compressed bool
}

func newGzipResponseWriter(w http.ResponseWriter) *gzipResponseWriter {
	return &gzipResponseWriter{w: w, status: http.StatusOK}
}

func (g *gzipResponseWriter) Header() http.Header { return g.w.Header() }

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decided {
		return
	}
	g.status = code
	g.wroteCode = true
	if code == http.StatusNoContent || code == http.StatusNotModified || code < 200 {
		g.decided = true
		g.w.WriteHeader(code)
	}
}

func (g *gzipResponseWriter) start(compress bool) {
	g.decided = true
	g.compressed = compress
	if compress {
		h := g.w.Header()
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		g.w.WriteHeader(g.status)
		gw := apiGzipPool.Get().(*gzip.Writer)
		gw.Reset(g.w)
		g.gw = gw
		return
	}
	if g.wroteCode {
		g.w.WriteHeader(g.status)
	}
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if g.decided {
		if g.compressed {
			return g.gw.Write(p)
		}
		return g.w.Write(p)
	}
	g.buf = append(g.buf, p...)
	if len(g.buf) < apiGzipMinBytes {
		return len(p), nil
	}
	canCompress := g.w.Header().Get("Content-Encoding") == "" && compressibleAPIType(g.w.Header().Get("Content-Type"))
	g.start(canCompress)
	if len(g.buf) > 0 {
		var err error
		if g.compressed {
			_, err = g.gw.Write(g.buf)
		} else {
			_, err = g.w.Write(g.buf)
		}
		g.buf = nil
		if err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (g *gzipResponseWriter) Flush() {
	if !g.decided {
		g.start(false)
		if len(g.buf) > 0 {
			_, _ = g.w.Write(g.buf)
			g.buf = nil
		}
	}
	if g.gw != nil {
		_ = g.gw.Flush()
	}
	if f, ok := g.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) Close() {
	if !g.decided {
		g.start(false)
		if len(g.buf) > 0 {
			_, _ = g.w.Write(g.buf)
			g.buf = nil
		}
		return
	}
	if g.gw != nil {
		_ = g.gw.Close()
		g.gw.Reset(io.Discard)
		apiGzipPool.Put(g.gw)
		g.gw = nil
	}
}

// Unwrap lets http.NewResponseController find the underlying ResponseWriter for write deadlines.
func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.w }
