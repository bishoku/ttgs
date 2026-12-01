// fixtures emits one Tempo v2 response for each golden case as newline-delimited JSON.
package main

import (
	"encoding/json"
	"log"
	"os"
	"ttgs/internal/fixture"
)

func main() {
	e := json.NewEncoder(os.Stdout)
	for i := range fixture.Cases {
		if err := e.Encode(map[string]any{"trace": fixture.Make(i), "status": "COMPLETE"}); err != nil {
			log.Fatal(err)
		}
	}
}
