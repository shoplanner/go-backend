import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest


TOOLS_DIR = Path(__file__).resolve().parent


class GenerationHelperTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temp_dir = tempfile.TemporaryDirectory()
        self.root = Path(self.temp_dir.name)
        self.bin_dir = self.root / "bin"
        self.bin_dir.mkdir()
        self.go_log = self.root / "go.log"
        for helper in ("goenum.py", "sqlc_helper.py"):
            shutil.copy2(TOOLS_DIR / helper, self.root / helper)
            os.utime(self.root / helper, (100, 100))
        fake_go = self.bin_dir / "go"
        fake_go.write_text(
            "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$GO_LOG\"\n",
            encoding="utf-8",
        )
        fake_go.chmod(fake_go.stat().st_mode | stat.S_IXUSR)

    def tearDown(self) -> None:
        self.temp_dir.cleanup()

    def run_helper(self, name: str, cwd: Path, **env: str) -> subprocess.CompletedProcess[str]:
        process_env = os.environ.copy()
        process_env.update(
            GO_LOG=str(self.go_log),
            PATH=f"{self.bin_dir}{os.pathsep}{process_env['PATH']}",
            PROJECT_ROOT=str(self.root),
            **env,
        )
        return subprocess.run(
            [sys.executable, str(self.root / name)],
            cwd=cwd,
            env=process_env,
            check=True,
            capture_output=True,
            text=True,
        )

    def assert_generator_ran(self) -> None:
        self.assertTrue(self.go_log.exists())

    def assert_generator_skipped(self) -> None:
        self.assertFalse(self.go_log.exists())

    def prepare_goenum(self) -> tuple[Path, Path]:
        package = self.root / "model"
        package.mkdir()
        source = package / "model.go"
        output = package / "model.enum.gen.go"
        source.write_text("package model\n", encoding="utf-8")
        output.write_text("package model\n", encoding="utf-8")
        return source, output

    def prepare_sqlc(self) -> tuple[Path, dict[str, Path], list[Path]]:
        config = self.root / "config" / "sqlc.yaml"
        config.parent.mkdir()
        config.write_text("version: '2'\n", encoding="utf-8")
        package = self.root / "repo"
        package.mkdir()
        sources = {"config": config}
        for name in ("schema.sql", "query.sql"):
            sources[name] = package / name
            sources[name].write_text("", encoding="utf-8")
        output_dir = package / "sqlgen"
        output_dir.mkdir()
        outputs = [output_dir / "db.go", output_dir / "query.sql.go"]
        for output in outputs:
            output.write_text("package sqlgen\n", encoding="utf-8")
        return package, sources, outputs

    def test_goenum_skips_up_to_date_output(self) -> None:
        source, output = self.prepare_goenum()
        os.utime(source, (100, 100))
        os.utime(output, (200, 200))

        result = self.run_helper("goenum.py", source.parent, GOFILE=source.name)

        self.assert_generator_skipped()
        self.assertIn("up to date", result.stdout)

    def test_goenum_regenerates_stale_output(self) -> None:
        source, output = self.prepare_goenum()
        os.utime(source, (200, 200))
        os.utime(output, (100, 100))

        self.run_helper("goenum.py", source.parent, GOFILE=source.name)

        self.assert_generator_ran()

    def test_goenum_generates_missing_output(self) -> None:
        source, output = self.prepare_goenum()
        output.unlink()

        self.run_helper("goenum.py", source.parent, GOFILE=source.name)

        self.assert_generator_ran()

    def test_goenum_regenerates_when_helper_is_newer(self) -> None:
        source, output = self.prepare_goenum()
        os.utime(source, (100, 100))
        os.utime(output, (200, 200))
        os.utime(self.root / "goenum.py", (300, 300))

        self.run_helper("goenum.py", source.parent, GOFILE=source.name)

        self.assert_generator_ran()

    def test_sqlc_skips_up_to_date_outputs(self) -> None:
        package, sources, outputs = self.prepare_sqlc()
        for source in sources.values():
            os.utime(source, (100, 100))
        for output in outputs:
            os.utime(output, (200, 200))

        result = self.run_helper("sqlc_helper.py", package)

        self.assert_generator_skipped()
        self.assertIn("up to date", result.stdout)
        self.assertFalse((package / "sqlc.yaml").exists())

    def test_sqlc_regenerates_when_any_source_is_newer(self) -> None:
        for changed_source in ("schema.sql", "query.sql", "config"):
            with self.subTest(changed_source=changed_source):
                package, sources, outputs = self.prepare_sqlc()
                for source in sources.values():
                    os.utime(source, (100, 100))
                for output in outputs:
                    os.utime(output, (200, 200))
                os.utime(sources[changed_source], (300, 300))

                self.run_helper("sqlc_helper.py", package)

                self.assert_generator_ran()
                self.go_log.unlink()
                shutil.rmtree(package)
                shutil.rmtree(self.root / "config")

    def test_sqlc_regenerates_when_any_output_is_stale(self) -> None:
        package, sources, outputs = self.prepare_sqlc()
        for source in sources.values():
            os.utime(source, (100, 100))
        os.utime(outputs[0], (200, 200))
        os.utime(outputs[1], (50, 50))

        self.run_helper("sqlc_helper.py", package)

        self.assert_generator_ran()

    def test_sqlc_generates_missing_outputs(self) -> None:
        package, _, outputs = self.prepare_sqlc()
        for output in outputs:
            output.unlink()

        self.run_helper("sqlc_helper.py", package)

        self.assert_generator_ran()

    def test_sqlc_regenerates_when_helper_is_newer(self) -> None:
        package, sources, outputs = self.prepare_sqlc()
        for source in sources.values():
            os.utime(source, (100, 100))
        for output in outputs:
            os.utime(output, (200, 200))
        os.utime(self.root / "sqlc_helper.py", (300, 300))

        self.run_helper("sqlc_helper.py", package)

        self.assert_generator_ran()


if __name__ == "__main__":
    unittest.main()
