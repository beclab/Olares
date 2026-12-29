package main

import (
	"log"
	"os"

	"github.com/beclab/Olares/cli/pkg/release/app"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: package-traffic REPOSITORY OUTPUT")
	}
	if err := app.NewManager(os.Args[1], os.Args[2]).PackageMesh(); err != nil {
		log.Fatal(err)
	}
}
