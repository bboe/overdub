import pathlib
import runpy
import sys

DEPLOY = pathlib.Path(__file__).resolve().parent / "deploy"


def main() -> None:
    script = "install.py"
    if sys.argv[1:2] == ["--uninstall"]:
        del sys.argv[1]
        script = "uninstall.py"
    runpy.run_path(str(DEPLOY / script), run_name="__main__")


if __name__ == "__main__":
    main()
