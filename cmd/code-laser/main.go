package main

import (
	"os"

	"code-laser/internal/laser"
)

func main() {
	os.Exit(laser.Run(os.Args[1:]))
}
