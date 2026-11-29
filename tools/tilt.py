#!/usr/bin/env python3
"""Fits the shelves studio/web/tilt.js plays a tilt with, and prints its SETS to paste there.

The tilt, at s dB/oct:
  full:    T(f) = s*log2(f/500)
  exclude: T(f) = s*(-sp(log2(183/f)) + sp(log2(f/2170))), sp(x) = log2(1 + 2^(10x))/10
The Q2 plays only peaks and shelves, so each mode is one fixed set of LSC and HSC bands at gain s*c,
fitted here across the rates the Q2 plays at. Needs numpy and scipy. python3 tools/tilt.py
"""
import numpy as np
from scipy.optimize import least_squares

RATES = [44100, 48000, 88200, 96000, 176400, 192000]
SLOPES = [2, -2, 1, -1, 0.25, -0.25]
F = np.geomspace(20, 16000, 240)  # where it must hold
TOP = np.geomspace(16000, 20000, 12)  # bilinear cramping: weighed less
EDGE = 3.0  # weight of the DC and Nyquist sums


def sp(x):
    return np.logaddexp2(0, 10 * x) / 10


MODES = {
    'full': lambda f: np.log2(f / 500),
    'mid': lambda f: -sp(np.log2(183 / f)) + sp(np.log2(f / 2170)),
}


def db(kind, freq, gain, q, f, rate):
    """eq.js's design and power: the RBJ shelf the Q2's peq_compile builds, in dB at f."""
    a = 10 ** (gain / 40)
    w = 2 * np.pi * freq / rate
    c, alpha = np.cos(w), np.sin(w) / (2 * q)
    r = 2 * np.sqrt(a) * alpha
    if kind == 'LSC':
        b = [a * ((a + 1) - (a - 1) * c + r), 2 * a * ((a - 1) - (a + 1) * c), a * ((a + 1) - (a - 1) * c - r)]
        d = [(a + 1) + (a - 1) * c + r, -2 * ((a - 1) + (a + 1) * c), (a + 1) + (a - 1) * c - r]
    else:
        b = [a * ((a + 1) + (a - 1) * c + r), -2 * a * ((a - 1) + (a + 1) * c), a * ((a + 1) + (a - 1) * c - r)]
        d = [(a + 1) - (a - 1) * c + r, 2 * ((a - 1) - (a + 1) * c), (a + 1) - (a - 1) * c - r]
    z = np.exp(-1j * 2 * np.pi * f / rate)
    h = (b[0] + b[1] * z + b[2] * z * z) / (d[0] + d[1] * z + d[2] * z * z)
    return 20 * np.log10(np.abs(h))


def total(kinds, freqs, qs, cs, s, f, rate, rounded=False):
    gains = [round(s * c, 2) if rounded else s * c for c in cs]
    return sum(db(k, fr, g, q, f, rate) for k, fr, g, q in zip(kinds, freqs, gains, qs) if g)


def residuals(kinds, freqs, qs, cs, target):
    out = []
    for rate in RATES:
        for s in SLOPES:
            out.append(total(kinds, freqs, qs, cs, s, F, rate) / s - target(F))
            out.append(0.3 * (total(kinds, freqs, qs, cs, s, TOP, rate) / s - target(TOP)))
    low = sum(c for k, c in zip(kinds, cs) if k == 'LSC')
    high = sum(c for k, c in zip(kinds, cs) if k == 'HSC')
    out.append(np.array([EDGE * (low - target(np.array(20.0))), EDGE * (high - target(np.array(20000.0)))]))
    return np.concatenate(out)


def fit(name, lows, highs):
    target = MODES[name]
    kinds = ['LSC'] * len(lows) + ['HSC'] * len(highs)
    n = len(kinds)
    f0 = np.array(lows + highs, float)
    x0 = np.concatenate([np.log2(f0), np.full(n, np.log2(0.6)), np.full(n, 1.5) * [(-1 if k == 'LSC' else 1) for k in kinds]])
    lo = np.concatenate([np.full(n, np.log2(20)), np.full(n, np.log2(0.1)), np.full(n, -12)])
    hi = np.concatenate([np.full(n, np.log2(20000)), np.full(n, np.log2(10)), np.full(n, 12)])
    split = lambda x: (2 ** x[:n], 2 ** x[n:2 * n], x[2 * n:])
    run = least_squares(lambda x: residuals(kinds, *split(x), target), x0, bounds=(lo, hi))
    freqs, qs, _ = split(run.x)
    # Snapped as the file keeps them, whole Hz and Q to 2 decimals, then c fitted again.
    freqs, qs = np.round(freqs), np.round(qs, 2)
    run = least_squares(lambda c: residuals(kinds, freqs, qs, c, target), run.x[2 * n:], bounds=(-12, 12))
    cs = np.round(run.x, 4)
    return [(k, int(f), float(q), float(c)) for k, f, q, c in zip(kinds, freqs, qs, cs)], target


def report(name, bands, target):
    kinds, freqs, qs, cs = zip(*bands)
    worst = lambda rates, f: max(np.abs(total(kinds, freqs, qs, cs, s, f, r, True) - s * target(f)).max()
                                 for r in rates for s in (2, -2))
    low = sum(c for k, c in zip(kinds, cs) if k == 'LSC') - float(target(np.array(20.0)))
    high = sum(c for k, c in zip(kinds, cs) if k == 'HSC') - float(target(np.array(20000.0)))
    print(f'// {name}: at ±2 dB/oct, 20 Hz-16 kHz, worst {worst(RATES[:4], F):.3f} dB (44.1-96 kHz),'
          f' {worst(RATES[4:], F):.3f} (176.4/192); 16-20 kHz {worst(RATES, TOP):.3f};'
          f' DC {low:+.3f}, Nyquist {high:+.3f} per dB/oct')
    print(f'    {name}: [')
    for k, f, q, c in bands:
        print(f"      {{ type: '{k}', freq: {f}, q: {q}, c: {c} }},")
    print('    ],')


if __name__ == '__main__':
    for name, lows, highs in [('full', [40, 120, 350], [900, 2600, 7000, 15000]),
                              ('mid', [30, 70, 150], [2600, 5500, 11000, 17000])]:
        report(name, *fit(name, lows, highs))
