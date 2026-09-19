package main

import (
	//"fmt"
	//"log"

	//"frumentius/greetings"
	"frumentius/internal/tui"
)



func main() {
	// Call your exported function or struct from internal/tui
	// (Note: identifiers must start with a Capital letter in tui.go to be exported)
	tui.Run() 
}
