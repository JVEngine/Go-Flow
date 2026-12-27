//go:build ignore

package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/JVEngine/Go-Flow/examples/library/greeting"
)

func main() {
	bindings := greeting.Bindings{
		Upper: func(ctx context.Context, value string) (string, error) {
			return strings.ToUpper(value), nil
		},
		AddTax: func(ctx context.Context, amount float64) (float64, error) {
			return amount * 1.1, nil
		},
	}
	message, err := greeting.Greet(context.Background(), bindings, "Ada")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	total, err := greeting.Total(context.Background(), bindings, 20)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(message)
	fmt.Printf("Total: %.2f\n", total)
}
