package streamrun

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakeClaude is the test binary run as claude: one turn per user line, which asks permission
// for Write and ends with a result that echoes the decision; "die" exits mid-turn.
func TestMain(m *testing.M) {
	if os.Getenv("STREAMRUN_FAKE") != "" {
		fakeClaude()
		return
	}
	os.Exit(m.Run())
}

func fakeClaude() {
	out := json.NewEncoder(os.Stdout)
	_ = out.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": "fake-1"})
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var l map[string]any
		_ = json.Unmarshal(in.Bytes(), &l)
		if l["type"] != "user" {
			continue
		}
		text := l["message"].(map[string]any)["content"].(string)
		_ = out.Encode(map[string]any{"type": "user", "isReplay": true, "message": map[string]any{"content": text}})
		if text == "die" {
			os.Exit(3)
		}
		_ = out.Encode(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "name": "Write", "input": map[string]any{"file_path": "x"}}}}})
		_ = out.Encode(map[string]any{"type": "control_request", "request_id": "r1", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Write", "input": map[string]any{"file_path": "x"}}})
		for in.Scan() {
			var r struct {
				Type     string `json:"type"`
				Response struct {
					Response map[string]any `json:"response"`
				} `json:"response"`
			}
			_ = json.Unmarshal(in.Bytes(), &r)
			if r.Type == "control_response" {
				_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "result": fmt.Sprint(r.Response.Response["behavior"])})
				break
			}
		}
	}
}

func TestStatusFollowsTheStreamAndDecideAnswersAsData(t *testing.T) {
	exe, _ := os.Executable()
	release := make(chan struct{})
	var mu sync.Mutex
	var statuses []Status
	var results []string
	s, err := Start(context.Background(), Options{
		Claude: exe, Env: append(os.Environ(), "STREAMRUN_FAKE=1"),
		Decide: func(_ context.Context, r Request) Decision {
			<-release
			return Decision{Allow: r.Tool == "Write"}
		},
		OnEvent: func(e Event) {
			mu.Lock()
			defer mu.Unlock()
			switch e.Kind {
			case "status":
				statuses = append(statuses, e.Status)
			case "result":
				results = append(results, e.Text)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Status() != Idle {
		t.Fatalf("status before a message: %s", s.Status())
	}
	if err := s.Send("go"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, Blocked)
	close(release)
	waitFor(t, s, Done)
	if s.ID() != "fake-1" {
		t.Errorf("id %q", s.ID())
	}
	if err := s.Send("die"); err != nil {
		t.Fatal(err)
	}
	_ = s.Wait()
	mu.Lock()
	defer mu.Unlock()
	if want := []Status{Working, Blocked, Working, Done, Working, Error}; !slices.Equal(statuses, want) {
		t.Errorf("statuses %v, want %v", statuses, want)
	}
	if !slices.Equal(results, []string{"allow"}) {
		t.Errorf("results %v", results)
	}
}

func waitFor(t *testing.T, s *Session, want Status) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if s.Status() == want {
			return
		}
	}
	t.Fatalf("status %s, want %s", s.Status(), want)
}
