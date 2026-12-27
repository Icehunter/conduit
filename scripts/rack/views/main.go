// Command views publishes verified rack-only resume views for large imports.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/icehunter/conduit/internal/session"
)

func main() {
	if err := session.ConfigureRack(); err != nil {
		panic(err)
	}
	failed := 0
	for _, path := range os.Args[1:] {
		n, size, err := session.PublishResumeView(path)
		fmt.Println(filepath.Base(path), n, size, err)
		if err != nil {
			failed++
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}
