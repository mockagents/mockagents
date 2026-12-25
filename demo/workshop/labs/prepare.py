"""Copy a small, non-conflicting set of examples into a new scratch directory."""
from pathlib import Path
import shutil

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
EXAMPLES = ROOT / "examples"
TARGET = ROOT / ".mockagents-lab"


def prepare():
    sources = [HERE / "parcel.yaml", HERE / "search.yaml"]
    for name in ("structured-output-agent", "vision-agent", "flaky-then-healthy-agent",
                 "rag-vector-collection", "hallucination-agent", "realtime-voice-agent",
                 "load-target-agent", "web-researcher", "summary-writer", "research-pipeline"):
        sources.append(EXAMPLES / (name + ".yaml"))
    # Extra local fixtures may claim the same model as a lesson.
    projects = {
        "invoices": ("extractor",),
        "dispatch": ("stock",),
        "incident": ("bulletin", "degraded", "digest", "interrupted",
                     "observer", "pipeline", "responder", "router"),
    }
    for project, names in projects.items():
        sources.extend(HERE.parent / project / "fixtures" / (name + ".yaml") for name in names)
    groups = {"agents": sources, "mcp": [EXAMPLES / "weather-mcp.yaml"],
              "a2a": [EXAMPLES / "a2a-server.yaml"]}
    for files in groups.values():
        for source in files:
            if not source.is_file():
                raise FileNotFoundError(f"Missing practice fixture: {source}")
    TARGET.mkdir(mode=0o700)
    for group, files in groups.items():
        folder = TARGET / group
        folder.mkdir()
        for source in files:
            if (folder / source.name).exists():
                raise ValueError(f"Duplicate filename: {source.name}")
            shutil.copyfile(source, folder / source.name)
        print(f"{len(files)} files in {folder}")
    (TARGET / "data").mkdir()


if __name__ == "__main__":
    try:
        prepare()
    except FileExistsError:
        raise SystemExit("Reuse .mockagents-lab or rename it to an unused .mockagents-lab-backup-<number> first.")
