#!/usr/bin/env python3
"""Backward-compatible launcher. Prefer running main.py.

Requires exactly one of --private / --network / --public and an --ssh-server target.
"""

import sys

from main import main


if __name__ == "__main__":
    sys.exit(main())
