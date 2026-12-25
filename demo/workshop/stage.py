"""Stage a portable local exercise directory for machines with the same OS and CPU."""
import argparse
import os
from pathlib import Path
import shutil
import sys

from workshop import ASSETS, HERE, ROOT, SUFFIX, build, execute


def stage(destination):
    destination = destination.resolve()
    if destination.is_relative_to(ROOT):
        raise ValueError("Choose a new directory outside the repository.")
    destination.mkdir(exist_ok=False)
    target = destination / "demo" / "workshop"
    binaries = target / "bin"
    binaries.mkdir(parents=True)
    for name in ("LICENSE", "NOTICE"):
        shutil.copyfile(ROOT / name, destination / name)
    sources = ["workshop.py", "monitor.py", "catalog.json", "README.md", "HOW_MOCKAGENTS_WORKS.md", "invoices/app.py",
               "dispatch/app.mts", "incident/main.go", "incident/main_test.go",
               "tests/test_workshop.py"]
    sources.extend("web/" + name for name, _ in ASSETS.values())
    for app in ("invoices", "dispatch", "incident"):
        sources.append(app + "/README.md")
        sources.extend(path.relative_to(HERE) for path in (HERE / app / "fixtures").glob("*.yaml"))
    for source in sources:
        path = HERE / source
        if path.is_symlink() or not path.resolve().is_relative_to(HERE):
            raise ValueError(f"Unexpected source: {path}")
        (target / source).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(path, target / source)
    build(binaries / ("mockagents" + SUFFIX), "./cmd/mockagents")
    build(binaries / ("incident" + SUFFIX), "./demo/workshop/incident")
    execute(["go", "run", "./tools/thirdpartynotices", "-o", destination / "THIRD_PARTY_NOTICES.md"],
            {**os.environ, "GOPROXY": "off", "GOWORK": "off"}, timeout=300)
    # Exercise the staged copy itself before telling the instructor it is ready.
    print(execute([sys.executable, target / "workshop.py", "check", "--prebuilt"],
                  {**os.environ, "PYTHONUTF8": "1"}, timeout=480))
    print(f"Ready in {destination}")
    print("From that directory run: python demo/workshop/workshop.py --prebuilt")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path, help="new directory under an existing parent")
    sys.stdout.reconfigure(errors="backslashreplace")
    try:
        stage(parser.parse_args().destination)
    except (OSError, RuntimeError, ValueError) as exc:
        sys.exit(f"Staging failed. Do not use an incomplete directory. {exc}")
