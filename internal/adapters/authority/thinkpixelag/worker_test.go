package thinkpixelag

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkerReplaysSameProofAfterTransientResponse(t *testing.T) {
	lease := Lease{
		RunID: "01950000-0000-7000-8000-000000000001", WorkerID: "01950000-0000-7000-8000-000000000002",
		LeaseID: "01950000-0000-7000-8000-000000000003", Fence: 1, StateVersion: 1, State: "ADMITTED",
		ExpiresAt: time.Now().Add(time.Minute).Truncate(time.Microsecond).Add(731 * time.Nanosecond),
	}
	var calls atomic.Int32
	key := "start-replay-key-0001"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/trusted/runs/"+string(lease.RunID)+"/worker/start" || r.Header.Get("Idempotency-Key") != key || string(body) != `{"lease_id":"01950000-0000-7000-8000-000000000003","fencing_token":1}` {
			t.Error("worker mutation changed its action or proof")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		result := lease
		result.State, result.StateVersion = "RUNNING", 2
		result.ExpiresAt = lease.ExpiresAt.Truncate(time.Microsecond)
		_ = json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(server.Close)
	worker := &Worker{base: server.URL, workerID: lease.WorkerID, client: server.Client()}
	start, err := worker.Start(t.Context(), lease, key)
	if err != nil || start.State != "RUNNING" || calls.Load() != 3 {
		t.Fatalf("expected the established START result after two same-key retries, got %v (%d calls)", err, calls.Load())
	}
}
