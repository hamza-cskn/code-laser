package main

func target(value int) int {
	return leaf(value)
}

func main() { _ = target(1) }
