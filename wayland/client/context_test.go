package client_test

import (
	"errors"
	"fmt"
	"log"

	"github.com/duxlabs-dev/dux-go/wayland/client"
)

// A dispatch loop that owns the goroutine, for when nothing else changes after setup.
func ExampleContext_Dispatch() {
	display, err := client.Connect("")
	if err != nil {
		log.Fatalf("Error connecting to Wayland server: %v", err)
	}

	registry, err := display.GetRegistry()
	if err != nil {
		log.Fatalf("Error getting Wayland registry: %v", err)
	}

	var seat *client.Seat
	registry.SetGlobalHandler(func(e client.RegistryGlobalEvent) {
		switch e.Interface {
		case client.SeatInterfaceName:
			seat = client.NewSeat(display.Context())
			err := registry.Bind(e.Name, e.Interface, e.Version, seat)
			if err != nil {
				log.Fatalf("unable to bind %s interface: %v", client.SeatInterfaceName, err)
			}
		}
	})
	display.Roundtrip()
	display.Roundtrip()

	keyboard, err := seat.GetKeyboard()
	if err != nil {
		log.Printf("Error getting keyboard: %v", err)
	}
	log.Printf("Got keyboard: %v\n", keyboard)

	for {
		err := display.Context().Dispatch()
		if err != nil {
			log.Printf("Dispatch error: %v\n", err)
		}
	}
}

// A dispatch loop on another goroutine, so wayland objects can change while it blocks.
func ExampleContext_GetDispatch() {
	display, err := client.Connect("")
	if err != nil {
		log.Fatalf("Error connecting to Wayland server: %v", err)
	}

	registry, err := display.GetRegistry()
	if err != nil {
		log.Fatalf("Error getting Wayland registry: %v", err)
	}

	var seat *client.Seat
	registry.SetGlobalHandler(func(e client.RegistryGlobalEvent) {
		switch e.Interface {
		case client.SeatInterfaceName:
			seat = client.NewSeat(display.Context())
			err := registry.Bind(e.Name, e.Interface, e.Version, seat)
			if err != nil {
				log.Fatalf("unable to bind %s interface: %v", client.SeatInterfaceName, err)
			}
		}
	})
	display.Roundtrip()
	display.Roundtrip()
	dispatchQueue := make(chan func() error)

	go func() {
		for {
			dispatchQueue <- display.Context().GetDispatch()
		}
	}()

	keyboard, err := seat.GetKeyboard()
	if err != nil {
		log.Printf("Error getting keyboard: %v", err)
	}
	log.Printf("Got keyboard: %v\n", keyboard)

	err = errors.Join(keyboard.Release(), seat.Release(), display.Context().Close())
	if err != nil {
		fmt.Printf("Error cleaning up: %v\n", err)
	}

	for {
		select {
		// Add other cases here to do other things
		case dispatchFunc := <-dispatchQueue:
			err := dispatchFunc()
			if err != nil {
				log.Printf("Dispatch error: %v\n", err)
			}
		}
	}
}
