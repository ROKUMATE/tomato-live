#!/bin/sh
# Makes the two font files in web/public/fonts from the variable fonts in
# https://github.com/google/fonts (ofl/aneklatin, ofl/anekdevanagari).
#   fonts.sh AnekLatin.ttf AnekDevanagari.ttf OUT
# Needs fonttools and brotli: python3 -m venv v && v/bin/pip install fonttools brotli
set -eu
latin=$1 devanagari=$2 out=$3
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# One width, and only the weights that the design uses.
fonttools varLib.instancer "$latin" wdth=100 wght=400:800 -o "$tmp/latin.ttf"
fonttools varLib.instancer "$devanagari" wdth=100 wght=400:800 -o "$tmp/devanagari.ttf"

pyftsubset "$tmp/latin.ttf" --flavor=woff2 --layout-features='*' --output-file="$out/anek-latin.woff2" \
  --unicodes=U+0000-00FF,U+0100-017F,U+02C6,U+02DA,U+02DC,U+2000-200A,U+2010-2015,U+2018-201E,U+2022,U+2026,U+202F,U+2039-203A,U+20B9,U+2212,U+00D7
pyftsubset "$tmp/devanagari.ttf" --flavor=woff2 --layout-features='*' --output-file="$out/anek-devanagari.woff2" \
  --unicodes=U+0900-097F,U+200C-200D,U+25CC
