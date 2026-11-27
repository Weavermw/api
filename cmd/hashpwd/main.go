package main

import (
	"fmt"
	"log"

	"github.com/konzani/buildflow/internal/auth"
)

func main() {
	hasher := auth.NewPasswordHasher()
	hash, err := hasher.HashPassword("pass1234")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Password hash:")
	fmt.Println(hash)
}
