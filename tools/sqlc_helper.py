import glob
import os
import shutil
import subprocess


config = os.path.join(os.environ["PROJECT_ROOT"], "config", "sqlc.yaml")
sources = [config, "schema.sql", "query.sql", __file__]
outputs = glob.glob(os.path.join("sqlgen", "*.go"))
output_dir = os.path.join(os.getcwd(), "sqlgen")

if outputs and min(map(os.path.getmtime, outputs)) >= max(
    map(os.path.getmtime, sources)
):
    print(f"sqlc: up to date {output_dir}")
else:
    _ = shutil.copy2(config, ".")
    _ = subprocess.run(["go", "tool", "github.com/sqlc-dev/sqlc/cmd/sqlc", "generate"])
    print(f"sqlc: generated {output_dir}")
    os.remove("sqlc.yaml")
