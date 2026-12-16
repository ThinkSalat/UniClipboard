package main

import (
	"os"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugins/privatenetwork"
)

func main() {
	if plugin.Serve(new(privatenetwork.Peer)) != nil {
		os.Exit(1)
	}
}
