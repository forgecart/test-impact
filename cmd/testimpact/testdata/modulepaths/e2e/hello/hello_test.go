package hello

import (
	"testing"

	"example.com/repo/libs/greet"
	"example.com/sdk/client"
)

func TestGreet(t *testing.T) {
	if greet.Hello() == "" {
		t.Fatal("no greeting")
	}
}

func TestDial(t *testing.T) {
	if client.Dial() == "" {
		t.Fatal("no address")
	}
}
