package main

import (
	"log"
	"os"

	"github.com/beclab/Olares/cli/pkg/release/traffic"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: package-traffic REPOSITORY OUTPUT")
	}
	if err := traffic.PackageRelease(os.Args[1], os.Args[2]); err != nil {
		log.Fatal(err)
	}
}
