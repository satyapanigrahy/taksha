"""Go-style flags: -x or --x, --x=value, flags before or after positionals."""


class FlagError(Exception):
    pass


class FlagSet:
    def __init__(self, name):
        self._fsname, self._defs, self.v = name, {}, {}

    def string(self, n, default="", help=""):
        self._defs[n] = ("s", default); self.v[n] = default

    def bool(self, n, default=False, help=""):
        self._defs[n] = ("b", default); self.v[n] = default

    def int(self, n, default=0, help=""):
        self._defs[n] = ("i", default); self.v[n] = default

    def __getattr__(self, n):
        try:
            return self.__dict__["v"][n.replace("_", "-")]
        except KeyError:
            raise AttributeError(n)

    def parse(self, args) -> list:
        pos, i = [], 0
        while i < len(args):
            a = args[i]
            i += 1
            if a == "--":
                pos += args[i:]
                break
            if not a.startswith("-") or a == "-":
                pos.append(a)
                continue
            n = a.lstrip("-")
            val = None
            if "=" in n:
                n, val = n.split("=", 1)
            if n in ("h", "help"):
                raise FlagError("help requested")
            if n not in self._defs:
                raise FlagError(f"flag provided but not defined: -{n}")
            kind = self._defs[n][0]
            if kind == "b":
                if val is None:
                    self.v[n] = True
                elif val.lower() in ("1", "t", "true"):
                    self.v[n] = True
                elif val.lower() in ("0", "f", "false"):
                    self.v[n] = False
                else:
                    raise FlagError(f"invalid boolean value \"{val}\" for -{n}")
                continue
            if val is None:
                if i >= len(args):
                    raise FlagError(f"flag needs an argument: -{n}")
                val, i = args[i], i + 1
            if kind == "i":
                try:
                    val = int(val)
                except ValueError:
                    raise FlagError(f'invalid value "{val}" for flag -{n}: parse error')
            self.v[n] = val
        return pos
