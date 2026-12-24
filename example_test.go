package clinq_test

import (
	"context"
	"os"
	"strings"

	"github.com/ashscodes/clinq"

	clinqjson "github.com/ashscodes/clinq/adapter/json"
)

func Example() {
	q, err := clinq.Compile("where(active).select(name, age).minBy(age)")
	if err != nil {
		panic(err)
	}

	input := `[
        {"name":"Alice","age":32,"active":true},
        {"name":"Bob","age":17,"active":false},
        {"name":"Dan","age":21,"active":true}
    ]`

	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := clinqjson.NewOutput(os.Stdout, clinqjson.JSONL)

	err = q.Run(context.Background(), src, out)
	if err != nil {
		panic(err)
	}

	// Output:
	// {"age":21,"name":"Dan"}
}
