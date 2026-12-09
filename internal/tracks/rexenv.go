package tracks

import (
	"context"
	"encoding/json"
	"os"
	"time"
)

// currentRexSession is the Rex session this process runs in. Rex 1.0 sets only REX_BLOCK in a pane, so
// when REX_SESSION is not there it asks Rex which session holds the block. Empty outside Rex.
func currentRexSession() string {
	if s := os.Getenv("REX_SESSION"); s != "" {
		return s
	}
	if os.Getenv("REX_BLOCK") == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, err := rexRun(ctx, "whoami", "--json")
	if err != nil {
		return ""
	}
	var w struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(b, &w) != nil {
		return ""
	}
	return w.SessionID
}
