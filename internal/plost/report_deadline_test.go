package plost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type reportResponseRecorder struct {
	*httptest.ResponseRecorder
	writeDeadline time.Time
}

func (w *reportResponseRecorder) SetWriteDeadline(deadline time.Time) error {
	w.writeDeadline = deadline
	return nil
}

func TestHistoricalPanelDeadlineAndCancellation(t *testing.T) {
	x := newTestApp(t)
	for _, path := range []string{"/api/sites/example.test/parts", "/api/share/test/parts", "/api/sites/example.test/summary?period=91d&interval=day", "/api/share/test/summary?period=91d&interval=day", "/api/sites/example.test/report?period=91d", "/api/share/test?period=91d", "/api/export/example.test?period=91d", "/api/v1/stats"} {
		w := &reportResponseRecorder{ResponseRecorder: httptest.NewRecorder()}
		start := time.Now()
		x.app.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.writeDeadline.Before(start.Add(reportComputeMax)) {
			t.Fatalf("%s would drop the connection before a historical panel can finish", path)
		}
	}

	client, disconnect := context.WithCancel(t.Context())
	defer disconnect()
	started := make(chan time.Time, 1)
	finished := make(chan struct{})
	handler := x.app.apiWithTimeout(func(_ http.ResponseWriter, r *http.Request) error {
		deadline, _ := r.Context().Deadline()
		started <- deadline
		<-r.Context().Done()
		return r.Context().Err()
	}, false, reportComputeMax)
	start := time.Now()
	go func() {
		defer close(finished)
		handler(httptest.NewRecorder(), httptest.NewRequestWithContext(client, "GET", "/", nil))
	}()
	if deadline := <-started; deadline.Before(start.Add(reportComputeMax)) {
		t.Fatal("panel query was given the short API time limit")
	}
	disconnect()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("panel query kept running after the client left")
	}
}
