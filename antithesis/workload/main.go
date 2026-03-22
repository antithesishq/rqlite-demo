// Package main implements the Antithesis workload driver for rqlite.
// It emits setup_complete once the rqlite cluster is reachable, then
// stays alive so Antithesis can run test commands from the test template.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/antithesishq/antithesis-sdk-go/lifecycle"
)

var nodeAddrs = []string{
	"http://rqlite-node-0:4001",
	"http://rqlite-node-1:4001",
	"http://rqlite-node-2:4001",
}

func main() {
	log.SetFlags(log.LstdFlags)
	log.SetPrefix("[workload] ")

	log.Println("waiting for rqlite cluster to become ready...")
	waitForCluster()

	log.Println("cluster is ready, signaling setup_complete")
	lifecycle.SetupComplete(map[string]any{"message": "rqlite cluster ready"})

	// Stay alive for Antithesis test commands.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Println("workload shutting down")
}

// waitForCluster polls the readiness endpoint on all nodes until at least
// one node is ready and reports having a leader.
func waitForCluster() {
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		for _, addr := range nodeAddrs {
			resp, err := client.Get(fmt.Sprintf("%s/readyz", addr))
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					log.Printf("node %s is ready", addr)
					return
				}
			}
		}
		time.Sleep(1 * time.Second)
	}
}
