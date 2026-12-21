# Ornate card art (Gitea #63)

The PNGs in this directory are **GENERATED**, not hand-made. Do not edit them;
re-run the generator.

| file | content |
| --- | --- |
| `clubs.png` `diamonds.png` `hearts.png` `spades.png` | one sprite sheet per suit, 13 cells in one row, rank order A 2..10 J Q K |
| `back.png` | the card back: manifest key `back_compass_sapphire` (the 4th back, pls's pick) |
| `atlas.json` | the cell mapping written by the generator (`client/card-art.mjs` and `card-art.test.mjs` are checked against it) |
| `colorblind/` | the same 52 cells from the supplied `colorblind` variant, generated separately so the normal deck is not overwritten |

Sheets are 1664x179 px (cell 128x179, 5:7), PNG8 with alpha, no metadata, so a
sheet is far below the 2048 px old-Android GPU limit.

## Source sheet (kept for reference, never committed)

The 8192x8192 vendor atlas (`ornate_cards_8k_atlas.png`, 42 329 227 bytes) and
`ornate_cards_manifest.json` live on the operator machine at
`~/.cardmaster-team/assets/fix8_d23/` (and are staged in `.team_assets/`, which
`.gitignore` excludes). The sheet also holds the colour-blind variant
(`colorblind_*` keys); #415 uses those cells and keeps the original atlas intact.

## Regenerate

```
python3 tools/build_card_art.py \
  ~/.cardmaster-team/assets/fix8_d23/ornate_cards_8k_atlas.png \
  ~/.cardmaster-team/assets/fix8_d23/ornate_cards_manifest.json
python3 tools/build_card_art.py \
  ~/.cardmaster-team/assets/fix8_d23/ornate_cards_8k_atlas.png \
  ~/.cardmaster-team/assets/fix8_d23/ornate_cards_manifest.json \
  --variant colorblind --out client/assets/cards/colorblind
```

Needs Pillow (pinned in `requirements.txt`). Output is deterministic and the
script prints every file written with its byte size. Rects always come from the
manifest (cells are not a grid from 0,0). A fresh clone needs no source: the
committed PNGs are what the client loads.
