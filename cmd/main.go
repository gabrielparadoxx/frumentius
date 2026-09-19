package main

import (
	//"fmt"
	//"log"

	//"frumentius/greetings"
	"frumentius/internal/tui"
)
/*
func main() {
	log.SetPrefix("greetings: ")
	log.SetFlags(0)

	message, err := greetings.Hello("")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println(message)
}*/


func main() {
	// Call your exported function or struct from internal/tui
	// (Note: identifiers must start with a Capital letter in tui.go to be exported)
	tui.Start() 
}
