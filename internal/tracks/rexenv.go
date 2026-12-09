package tracks

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"time"
)

// currentRexSession is the Rex session this process runs in. Rex 1.0 sets only REX_BLOCK in a pane, so
// when REX_SESSION is not there it asks Rex which session holds the block. Empty outside Rex.
// rexBlockSessions caches rex whoami per block: a hook process asks more than once.
var rexBlockSessions sync.Map

func currentRexSession() string {
	if s := os.Getenv("REX_SESSION"); s != "" {
		return s
	}
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return ""
	}
	if s, ok := rexBlockSessions.Load(block); ok {
		return s.(string)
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
	rexBlockSessions.Store(block, w.SessionID)
	return w.SessionID
}
