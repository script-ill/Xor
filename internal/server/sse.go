package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/script-ill/xor/internal/store"
)

// HandleSSE streams task events to browsers and the CLI in real time.
func HandleSSE(s *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		taskID := r.PathValue("id")
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		var after int64
		if v := r.URL.Query().Get("after"); v != "" {
			fmt.Sscanf(v, "%d", &after)
		}
		ctx := r.Context()
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		fmt.Fprint(w, ": connected\n\n")
		fl.Flush()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				events, err := s.EventsAfter(ctx, taskID, after, 100)
				if err != nil {
					return
				}
				for _, ev := range events {
					after = ev.ID
					fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Kind, mustJSON(ev))
				}
				fl.Flush()
			}
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
