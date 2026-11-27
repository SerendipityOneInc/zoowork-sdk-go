// Command quickstart creates a temporary Agent, runs one turn, and cleans up.
package main

import (
	"context"
	"log"
	"os"
	"time"

	zoowork "github.com/SerendipityOneInc/zoowork-sdk-go"
	"github.com/SerendipityOneInc/zoowork-sdk-go/internal/smoke"
)

func main() {
	client, err := zoowork.NewClient(zoowork.Config{})
	if err != nil {
		log.Fatal(err)
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := smoke.Run(ctx, client, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
