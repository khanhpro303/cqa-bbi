# Google Sans

Self-hosted so pages never call Google at runtime (the CSP only allows fonts from this site).

- Source: [google/fonts, ofl/googlesans](https://github.com/google/fonts/tree/main/ofl/googlesans), release v14.000, SIL Open Font License 1.1 (`OFL.txt`).
- `google-sans-v14.css` is the only place that declares the font. `index.html`, `privacy-policy.html` and `backend/mcp/oauth.go` link it.
- App styles use the font through `--cqa-font` (`src/styles/surfaces.css`). Do not name a font in a component.

## Why one file per style

Google Fonts splits Latin and Vietnamese into separate files. Text typed on a Mac or iPhone can hold decomposed letters (`e` + `◌̂` + `◌́`), and a browser cannot combine a letter and its marks from two files, so some letters fall back to another font. Each file here holds Latin, Vietnamese, the combining marks, currency signs, arrows and math signs together.

## Rebuild

Files under `/assets/` are cached for a year, so give new files a new version in their names and update the links above.

```sh
pip install fonttools brotli
U='U+0000-024F,U+0259,U+02B0-036F,U+1E00-1EFF,U+2000-206F,U+2070-209F,U+20A0-20CF,U+2100-214F,U+2190-21FF,U+2200-22FF'
# No `calt`: in this font it only turns words such as "g_logo" into logos.
F='kern,mark,mkmk,ccmp,locl,liga,clig,rlig,rclt,tnum,pnum,lnum,case,frac,numr,dnom,sups,subs,ordn,zero'
pyftsubset 'GoogleSans[GRAD,opsz,wght].ttf' --unicodes="$U" --layout-features="$F" --output-file=subset.ttf
fonttools varLib.instancer subset.ttf GRAD=0 -o instance.ttf
fonttools ttLib.woff2 compress -o google-sans-v14.woff2 instance.ttf
# Repeat with 'GoogleSans-Italic[GRAD,opsz,wght].ttf' for the italic file.
```
