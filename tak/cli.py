"""tak command line entry point."""
import sys

from . import gate
from .commands import Fail, run_cli
from .env import Terminal
from .run import CommandError
from .start import Stop


def main(argv=None, T=None):
    T = T or Terminal()
    try:
        run_cli(T, list(sys.argv[1:] if argv is None else argv))
    except gate.Pending:
        return 3
    except gate.Declined:
        T.say("Stopped at your request. Nothing more was changed.")
    except (Fail, CommandError, Stop, ValueError, EOFError, gate.NoPending) as e:
        print("tak:", e, file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        return 130
    return 0
