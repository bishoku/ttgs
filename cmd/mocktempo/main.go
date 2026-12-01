package main

import (
	"log"
	"net/http"
	"ttgs/internal/fixture"
)

func main() { log.Fatal(http.ListenAndServe(":3200", fixture.Handler(10000))) }
