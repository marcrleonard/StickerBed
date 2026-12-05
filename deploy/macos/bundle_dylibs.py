#!/usr/bin/env python3
"""Make a Mac app's programs and plugins load only libraries inside the app.

    bundle_dylibs.py APP ORIGIN=PATH_IN_APP [ORIGIN=PATH_IN_APP ...]

Each argument names a program or plugin already copied into the app and
where it came from (its Homebrew path, or the same path for the app's own
program); the origin is needed to work out @loader_path and @rpath
references. Every library they load that isn't part of macOS is copied
into Contents/Frameworks, along with everything those load in turn, and
every reference is rewritten to @executable_path/../Frameworks/<name>.
That path works for all of them, because every program in the app sits one
folder below Contents (MacOS, Helpers) and plugins are loaded into those
programs. Finally every Mach-O file in the app is checked: any reference
still outside the app fails the build.

Only the standard library; runs with the python3 from Xcode's command line
tools. Uses otool and install_name_tool.
"""
import os
import shutil
import subprocess
import sys

SYSTEM = ("/usr/lib/", "/System/")
OURS = "@executable_path/../Frameworks/"
MACHO_MAGIC = {b"\xcf\xfa\xed\xfe", b"\xce\xfa\xed\xfe", b"\xca\xfe\xba\xbe", b"\xfe\xed\xfa\xcf"}


def run(*args):
    return subprocess.run(args, check=True, capture_output=True, text=True).stdout


def is_macho(path):
    try:
        with open(path, "rb") as f:
            return f.read(4) in MACHO_MAGIC
    except OSError:
        return False


def install_id(path):
    out = run("otool", "-D", path).splitlines()
    return out[1].strip() if len(out) > 1 else None


def references(path):
    """The libraries a Mach-O file loads, without its own install name."""
    own = install_id(path)
    refs = []
    for line in run("otool", "-L", path).splitlines()[1:]:
        ref = line.strip().split(" (compatibility")[0].strip()
        if ref and ref != own and ref not in refs:
            refs.append(ref)
    return refs


def rpaths(path):
    out, found = run("otool", "-l", path).splitlines(), []
    for i, line in enumerate(out):
        if line.strip() == "cmd LC_RPATH":
            for follow in out[i + 1:i + 4]:
                follow = follow.strip()
                if follow.startswith("path "):
                    found.append(follow[5:].rsplit(" (offset", 1)[0])
    return found


def resolve(ref, origin, exe_dir):
    """Where the library a reference names is, on this Mac."""
    loader_dir = os.path.dirname(origin)

    def expand(p):
        return p.replace("@loader_path", loader_dir).replace("@executable_path", exe_dir)

    if ref.startswith("@rpath/"):
        for rp in rpaths(origin):
            cand = os.path.join(expand(rp), ref[len("@rpath/"):])
            if os.path.exists(cand):
                return os.path.realpath(cand)
        # Homebrew's own lib folder is where @rpath libraries usually are.
        for prefix in ("/opt/homebrew/lib", "/usr/local/lib"):
            cand = os.path.join(prefix, ref[len("@rpath/"):])
            if os.path.exists(cand):
                return os.path.realpath(cand)
        return None
    cand = expand(ref)
    return os.path.realpath(cand) if os.path.exists(cand) else None


def main():
    app = os.path.abspath(sys.argv[1])
    frameworks = os.path.join(app, "Contents", "Frameworks")
    os.makedirs(frameworks, exist_ok=True)
    queue, copied, problems = [], {}, []
    for arg in sys.argv[2:]:
        origin, in_app = arg.split("=", 1)
        origin = os.path.realpath(origin)
        queue.append((os.path.abspath(in_app), origin, os.path.dirname(origin)))

    while queue:
        path, origin, exe_dir = queue.pop(0)
        changes = []
        for ref in references(path):
            if ref.startswith(SYSTEM) or ref.startswith(OURS):
                continue
            name = os.path.basename(ref)
            if name not in copied:
                src = resolve(ref, origin, exe_dir)
                if src is None:
                    problems.append(f"{os.path.relpath(path, app)}: can't find {ref}")
                    continue
                dest = os.path.join(frameworks, name)
                shutil.copy2(src, dest)
                os.chmod(dest, 0o755)
                run("install_name_tool", "-id", OURS + name, dest)
                copied[name] = src
                queue.append((dest, src, exe_dir))
            changes += ["-change", ref, OURS + name]
        if changes:
            run("install_name_tool", *changes, path)

    # Every Mach-O file in the app must now load only macOS's libraries
    # and its own.
    for root, _, files in os.walk(os.path.join(app, "Contents")):
        for f in files:
            p = os.path.join(root, f)
            if os.path.islink(p) or not is_macho(p):
                continue
            for ref in references(p):
                if not (ref.startswith(SYSTEM) or ref.startswith(OURS)):
                    problems.append(f"{os.path.relpath(p, app)} still loads {ref}")

    for name, src in sorted(copied.items()):
        print(f"  bundled {name}  ({src})")
    if problems:
        print("\n".join(problems), file=sys.stderr)
        sys.exit(f"{len(problems)} library problem(s); the app would still need Homebrew")
    print(f"{len(copied)} libraries bundled; nothing outside the app is loaded.")


if __name__ == "__main__":
    main()
