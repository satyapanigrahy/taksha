"""Run external programs, echoing each command (port of internal/run)."""
import os
import shutil
import subprocess
import sys


class CommandError(Exception):
    pass


class Runner:
    def __init__(self, dir=None, out=None, dry_run=False):
        self.dir, self.out, self.dry_run = dir, out or print, dry_run

    def run(self, name, *args):
        self.out(f"$ {name} {' '.join(args)}")
        if self.dry_run:
            return
        try:
            p = subprocess.run([name, *args], cwd=self.dir, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        except OSError as e:
            raise CommandError(f"{name}: {e}")
        if p.stdout:
            self.out(p.stdout.rstrip("\n"))
        if p.returncode:
            raise CommandError(f"{name} {' '.join(args)}: exit status {p.returncode}")

    def output(self, name, *args) -> str:
        if self.dry_run:
            self.out(f"$ {name} {' '.join(args)}")
            return ""
        try:
            p = subprocess.run([name, *args], cwd=self.dir, capture_output=True, text=True)
        except OSError as e:
            raise CommandError(f"{name} {' '.join(args)}: {e}")
        if p.returncode:
            raise CommandError(f"{name} {' '.join(args)}: exit status {p.returncode}: {p.stderr.strip()}")
        return p.stdout.strip()


def need(*tools):
    for t in tools:
        if not shutil.which(t):
            raise CommandError(f"{t} is not installed or not on PATH")
