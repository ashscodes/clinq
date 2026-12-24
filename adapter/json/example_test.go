package json_test

import (
	"context"
	"os"
	"strings"

	"github.com/ashscodes/clinq"

	clinqjson "github.com/ashscodes/clinq/adapter/json"
)

func ExampleNewOutput() {
	q, err := clinq.Compile("select(name)")
	if err != nil {
		panic(err)
	}

	input := "{\"name\":\"Alice\"}\n{\"name\":\"Charlie\"}\n"
	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := clinqjson.NewOutput(os.Stdout, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)
	if err != nil {
		panic(err)
	}

	// Output:
	// {"name":"Alice"}
	// {"name":"Charlie"}
}
