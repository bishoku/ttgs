package fixture

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"ttgs/internal/model"
)

func Handler(count int) http.Handler {
	return TraceHandler(count, Make)
}

// TraceHandler serves consecutive, one-second fixture slots starting at Epoch.
// makeTrace receives the zero-based slot used for both search and trace lookup.
func TraceHandler(count int, makeTrace func(int) model.Trace) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, _ := strconv.ParseInt(q.Get("start"), 10, 64)
		end, _ := strconv.ParseInt(q.Get("end"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit < 1 {
			limit = 20
		}
		rows := []map[string]string{}
		filter := q.Get("q")
		if filter != "" && filter != "{}" {
			http.Error(w, "mock supports {} only", 400)
			return
		}
		for n := max(int64(0), start-Epoch); n < int64(count) && n <= end-Epoch && len(rows) < limit; n++ {
			rows = append(rows, map[string]string{"traceID": fmt.Sprintf("%032x", n+1)})
		}
		json.NewEncoder(w).Encode(map[string]any{"traces": rows})
	})
	mux.HandleFunc("GET /api/v2/traces/{id}", func(w http.ResponseWriter, r *http.Request) {
		n, e := strconv.ParseInt(strings.TrimLeft(r.PathValue("id"), "0"), 16, 64)
		if e != nil || n < 1 || n > int64(count) {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"trace": makeTrace(int(n - 1)), "status": "COMPLETE"})
	})
	return mux
}
