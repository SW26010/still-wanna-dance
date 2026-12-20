"""Compare backend source and regression-test surface at fixed Git revisions."""
import json
import subprocess
from collections import Counter

TAGS = ("v1.2.3", "v1.5.0", "v1.6.0", "v1.6.3", "v1.7.0-rc.2")
PATHS = ("cmd/*.go", "internal/*.go")


def git(*args):
    return subprocess.check_output(["git", *args], encoding="utf8").splitlines()


def snapshot(ref):
    rev, = git("rev-parse", "--verify", ref + "^{commit}")
    result = Counter()
    for line in git("grep", "-c", "^", rev, "--", *PATHS):
        _, path, count = line.rsplit(":", 2)
        group = "test" if path.endswith("_test.go") else "source"
        result[group + "_lines"] += int(count)
        result[group + "_files"] += 1
    return dict(revision=rev, **result)


def change(rev):
    result = Counter()
    for line in git("diff", "--no-renames", "--numstat", rev + "^", rev, "--", *PATHS, "docs/*.md"):
        added, removed, path = line.split("\t")
        if path.startswith("docs/"):
            result["docs_files"] += 1
            continue
        group = "test" if path.endswith("_test.go") else "source"
        result[group + "_files"] += 1
        result[group + "_added"] += int(added)
        result[group + "_removed"] += int(removed)
    return dict(result)


def history():
    # Count merged work once, as a change against the first parent.
    modules = {}
    interval = TAGS[0] + ".." + TAGS[-1]
    for line in git("log", "--first-parent", "--diff-merges=first-parent", "--no-renames",
                    "--format=%H", "--numstat", interval, "--", *PATHS, ":(exclude)**/*_test.go"):
        if not line:
            continue
        if "\t" not in line:
            touched = set()
            continue
        added, removed, path = line.split("\t")
        module = "/".join(path.split("/")[:2])
        stats = modules.setdefault(module, Counter())
        stats["commits"] += int(module not in touched)
        touched.add(module)
        stats["added"] += int(added)
        stats["removed"] += int(removed)
    return modules


if __name__ == "__main__":
    print(json.dumps(dict(tags={tag: snapshot(tag) for tag in TAGS},
                          history=history(),
                          changes={rev: change(rev) for rev in ("aed2f8c4", "874fd12c", "310de851", "138076a8")}),
                     sort_keys=True, indent=2))
