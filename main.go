package main

import (
	"log"
	"net/http"
)

var listenAndServe = http.ListenAndServe

func run() error {
	addr, err := LoadConfig()
	if err != nil {
		return err
	}

	handler := http.HandlerFunc(HealthServer)

	return listenAndServe(addr, handler)
}

func main() {
	log.Fatal(run())
}