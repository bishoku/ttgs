package main

import (
	"log"
	"os"
	"ttgs/internal/api"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: topologybench output-directory")
	}
	if e := api.BenchmarkTopology(os.Args[1]); e != nil {
		log.Fatal(e)
	}
}
