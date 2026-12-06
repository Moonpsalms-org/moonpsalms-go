#!/usr/bin/env python3
"""Run a local command with postgres18 credentials passed only in its environment."""
import os
import subprocess
import sys
from urllib.parse import quote


def main():
    if len(sys.argv) < 2:
        sys.exit("usage: python3 scripts/dev-postgres.py <command> [args...]")
    # Capture only the two needed values. Nothing is printed or persisted.
    result = subprocess.run(
        ["docker", "exec", "postgres18", "sh", "-c",
         'printf "%s\\n%s" "$POSTGRES_USER" "$POSTGRES_PASSWORD"'],
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False,
    )
    if result.returncode:
        sys.exit("Cannot access postgres18 credentials through Docker.")
    user, separator, password = result.stdout.decode().partition("\n")
    if not separator or not user or not password:
        sys.exit("postgres18 has no configured login credentials.")
    environment = os.environ.copy()
    environment["DATABASE_URL"] = (
        f"postgres://{quote(user, safe='')}:{quote(password, safe='')}"
        "@127.0.0.1:5432/moon?sslmode=disable"
    )
    # The command must not print its environment. The backend sanitizes connection errors.
    os.execvpe(sys.argv[1], sys.argv[1:], environment)


if __name__ == "__main__":
    main()
