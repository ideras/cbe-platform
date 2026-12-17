"""One hidden case, in a process of its own: cases.py FUNCTION NUMBER. It prints nothing and ends with 0 when the case passes."""
import os
import sys

sys.path.insert(0, os.getcwd())
CASES = {
    "sumar": [([1, 2, 3], 6), ([], 0), ([-4, 4, -1], -1)],
    "cima": [([1, 2, 3], 3), ([], None)],
}

function, number = sys.argv[1], int(sys.argv[2])
given, expected = CASES[function][number]

import pila  # noqa: E402  (the student's file; after the case is read, so that a mistake in it is the student's)

got = getattr(pila, function)(list(given))
if got != expected:
    sys.exit(f"esperado {expected}, obtenido {got}")
