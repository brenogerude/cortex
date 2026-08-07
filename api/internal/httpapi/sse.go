// internal/httpapi/sse.go
package httpapi

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/health"
	"cortex/api/internal/types"
)

// datasetsOnConnect is the set emitted once immediately after a client connects
// so the UI paints from the warm store without waiting for the first change.
var datasetsOnConnect = []string{
	"telemetry",
	string(types.CardDrives), string(types.CardFilesystems),
	string(types.CardScrub), string(types.CardSnapshots), string(types.CardMounts),
	string(types.CardDisks),
	ModulesEvent,
}

// events is the single multiplexed SSE stream. Each frame names its dataset and
// carries an incrementing id; only the changed dataset is pushed thereafter.
func (h *handlers) events(c *gin.Context) {
	sub, cancel := h.store.Subscribe()
	defer cancel()

	id := 0
	for _, name := range datasetsOnConnect {
		id++
		writeSSE(c, name, id, h.snapshotFor(name))
	}

	c.Stream(func(io.Writer) bool {
		select {
		case _, ok := <-sub.Wake():
			if !ok {
				return false
			}
			for _, name := range sub.Drain() {
				id++
				writeSSE(c, name, id, h.snapshotFor(name))
			}
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}

// snapshotFor maps a dataset name to its current value in the warm store.
func (h *handlers) snapshotFor(name string) any {
	switch name {
	case "telemetry":
		t := h.store.Telemetry()
		t.Status, _, _ = health.Judge(t, h.health.Get())
		return t
	case ModulesEvent:
		return h.moduleList()
	default:
		if slot, ok := h.store.Card(types.CardId(name)); ok {
			return slot
		}
		return nil
	}
}

// writeSSE emits one named SSE frame: `event:`, `id:`, then the JSON `data:`.
func writeSSE(c *gin.Context, event string, id int, v any) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	writeFrame(c.Writer, event, id, v)
	c.Writer.Flush()
}

// writeFrame writes one SSE frame body.
func writeFrame(w io.Writer, event string, id int, v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintf(w, "event: %s\nid: %d\ndata: %s\n\n", event, id, b)
}
