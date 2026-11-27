// Command quickstart creates a temporary Agent, runs one turn, and cleans up.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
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
	interrupted, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(interrupted, 2*time.Minute)
	defer cancel()
	if err := smoke.Run(ctx, client, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
