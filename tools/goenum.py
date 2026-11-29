import os

import sh

suffix = ".enum.gen"
source = os.environ["GOFILE"]
path = source.removesuffix(".go") + suffix + ".go"
path = os.path.join(os.getcwd(), path)
latest_source = max(os.path.getmtime(source), os.path.getmtime(__file__))

if os.path.exists(path) and os.path.getmtime(path) >= latest_source:
    print(f"go-enum: up to date {path}")
else:
    sh.go(
        [
            "tool",
            "github.com/abice/go-enum",
            "--marshal",
            "--names",
            "--values",
            "--sql",
            "--output-suffix",
            suffix,
        ],
    )
    print(f"go-enum: generated {path}")
