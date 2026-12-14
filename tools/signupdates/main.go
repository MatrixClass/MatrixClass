package main

import (
	"log"
	"os"

	"nexlab/internal/updatepkg"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: signupdates <release-dir> <tag>")
	}
	if err := updatepkg.Sign(os.Args[1], os.Args[2], os.Getenv("MATRIXCLASS_UPDATE_PUBLIC_KEY"), os.Getenv("MYGO_UPDATER_PRIVATE_KEY")); err != nil {
		log.Fatal(err)
	}
}
