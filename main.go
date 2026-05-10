package main

import (
	"os"

	"github.com/SaqrWare/gdrive-sync/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
