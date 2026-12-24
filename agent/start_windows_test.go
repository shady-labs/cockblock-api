package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

func TestServiceStopsDuringReport(t *testing.T) {
	for name, command := range map[string]svc.Cmd{"stop": svc.Stop, "shutdown": svc.Shutdown} {
		t.Run(name, func(t *testing.T) {
			reportStarted := make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(reportStarted)
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				}
			}))
			defer receiver.Close()
			defer cancel()

			requests := make(chan svc.ChangeRequest, 1)
			defer close(requests)
			statuses := make(chan svc.Status, 4)
			exit := make(chan uint32, 1)
			go func() {
				_, code := serve(requests, statuses, func(ctx context.Context) {
					_ = report(ctx, receiver.Client(), receiver.URL, "test", sample{})
				})
				exit <- code
			}()
			status := <-statuses
			if status.State != svc.Running || status.Accepts != svc.AcceptStop|svc.AcceptShutdown {
				t.Fatalf("unexpected service status: %+v", status)
			}
			select {
			case <-reportStarted:
			case <-time.After(3 * time.Second):
				t.Fatal("report never started")
			}
			requests <- svc.ChangeRequest{Cmd: svc.Interrogate}
			if current := <-statuses; current != status {
				t.Fatalf("interrogation returned %+v, want %+v", current, status)
			}
			requests <- svc.ChangeRequest{Cmd: command}
			select {
			case code := <-exit:
				if code != 0 || (<-statuses).State != svc.StopPending {
					t.Fatalf("unexpected service exit: %d", code)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("service did not cancel its report")
			}
		})
	}
}
