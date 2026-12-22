package balrepl_test

import (
	"context"
	"fmt"

	"github.com/snelusha/balrepl"
)

func ExampleSession() {
	s, err := balrepl.New()
	if err != nil {
		panic(err)
	}
	for _, text := range []string{
		"int x = 20;",
		"function twice(int n) returns int => n * 2;",
		"twice(x) + 2",
	} {
		result, err := s.Eval(context.Background(), balrepl.Source{Text: text})
		if err != nil {
			panic(err)
		}
		if result.Value != nil {
			fmt.Println(result)
		}
	}
	// Output: 42
}
