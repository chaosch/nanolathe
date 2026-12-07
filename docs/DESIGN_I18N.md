# Interface translation

Nanolathe's own interface can be read in another language than English:
Ukrainian (issue #144, user-authorized 2026-10-21) and Simplified Chinese.
This document is the design.

## Catalogs

`internal/i18n` holds one catalog per language, `locales/<code>.json`,
embedded in the binary. A catalog maps the English text the interface already
draws to its translation, the way retail's `translate.tdf` keys its sections
by the English words. There are no identifiers to keep in step with the
code:

- text with no entry is drawn as written, so a new or reworded string stays
  readable in English until the catalog catches up;
- an entry whose English no longer appears is harmless.

A key containing `{}` or `{#}` is a pattern. `{}` matches a run of text and
`{#}` a number; the translation places the runs at its own `{}` in order, or
at `{1}`, `{2}`… by number when the language orders them differently. A run a
pattern captures is translated too (two levels deep), so a sentence assembled
from translated parts, such as an action label inside a description, reads as
one. Longer keys are tried first, so a specific sentence wins over a general
one. Exact strings are looked up directly; pattern results are kept in a
bounded cache.

English is the source language and has no catalog. `SetLanguage` selects a
catalog; one that fails to load leaves English with a notice.

## Where text is translated

Translation is presentation only. Nothing the simulation, saves or replays
compute reads it.

The Nanolathe screen sets all its text through `internal/platform/screenkit`.
`Font.Measure`, `Font.Draw` and `Font.Wrap` translate a run before measuring
or setting it, so the layout measures what is drawn. Several kinds of text
set `Style.Verbatim` instead:

- text the player typed;
- keyboard legends;
- lines `Wrap` already translated;
- the screen's kept capitals (`nlUICache.upperCase`, translated once and
  then kept);
- a fitted line (`nlUICache.fit` translates before it shrinks or elides, so
  eliding never leaves an English fragment no entry matches);
- a unit viewer label, which the viewer translates before it fits the label
  on the CPU (`unitViewerFitText`).

The unit viewer's CPU measurements use the same Verbatim choice as drawing.
Its info rows store their final spelling: UI labels and notes are translated
before measuring or wrapping, while authored descriptions, weapon names,
side and movement keys retain their spelling. Drawing those stored rows is
Verbatim. A language change rebuilds the retained rows, including when an
optional font download finishes while the viewer is open. Unit names, IDs,
content names and search input also draw and measure Verbatim, even when
their text happens to match a catalog key or pattern. Long viewer text wraps
between complete Unicode characters.

The kept capitals, wrapped lines and fitted lines start over when the
language changes.

`Font.Wrap` breaks Latin and Cyrillic text at spaces only. A run of
full-width characters, such as Chinese, may also break between any two of
them; a closing mark written against the text before it (`。`, `，`, `”`…)
travels with that text, and an opening mark (`“`, `（`…) with the text after
it, so neither starts or ends a line. Marks set off by spaces, such as the
` · ` separator, break as words.

Where a translation runs longer than the English the screen was laid out for,
the layout gives way:

- a card's value line shrinks to the room left of its lamps;
- the "What it changes" list starts its second column past the first
  column's widest line.

## Fonts

The film faces (Barlow) have no Cyrillic or Han. `tools/film-font-cyrillic`
appends Cyrillic glyphs from Fira Sans to the shared atlases, scaled to
Barlow's cap height. `tools/film-font-cjk` writes the full-width characters
a catalog uses from Noto Sans SC into separate `display-cjk` and `body-cjk`
atlases, leaving the shared pair unchanged. These glyphs are rasterized at
about half the Latin resolution: each carries a `scale` (face units per atlas
texel) that the film rasterizer and `screenkit` apply to its size, border and
mip choice. `internal/film/assets/README.md` records the pinned source,
tool versions and reproduction command.

The executable embeds the optional pair and decodes it on the first Chinese
selection. The browser fetches it on demand from the current host build's
content-addressed assets, verifies all four files, and delivers them together.
English and Ukrainian never request or decode these additions. While a fetch
runs, the previous language stays active. A failure leaves that interface
readable and the Chinese choice available for another Apply; the saved choice
is retained for the next launch too. Choosing another language cancels pending
activation. Successful completion activates Chinese on a host step, and every
screen refreshes its retained fonts before drawing. Loaded glyphs are kept for
the rest of the process; ordinary draws do not upload them again.

### The retail GAF faces

The retained interface does not draw text: its captions are GAF art. Its
three text sizes therefore have their own `-cjk` atlases — `tiny`, `small` and
`normal`, rasterized as single-colour masks at 12, 16 and 20 pixels and inked
in the game's palette. A tier's glyph is already classified by size
(`PickTier`), so a translating run keeps the authored metrics instead of
scaling one face down.

`AtlasGlyph.Frame` re-encodes the atlas' luminance as palette indices 64..79
and reserves 79 for the baked outline, which a plain `UIBlit` writes into the
framebuffer. Painting that ramp through the light table instead, so a
translated line takes the colour of the Latin art beside it, is still open:
the front-end faces are shaded art rather than masks, and every single-index
substitute tried so far mismatched either the colour or the letterform.

### Battle command buttons

The command bar's buttons are art too, so a catalog entry cannot reach them.
`ReplaceCommandButtons` renders the translated caption into a copy of the
common GAF's button frames — cap, pressed and disabled alike — and copies
those frames over the HUD's `common` GAF.

The replacement is a one-time mutation, so its two preconditions have to hold
at once: the interface language is live, and the battle's `common` GAF is
already loaded. HUD construction satisfies the second but not, on every entry
path, the first — a save restored while a language was still settling builds
its HUD before the language lands, and the call there is refused. The
replacement therefore runs from `commitBattleCandidate`, the one point every
windowed entry passes through (map, mission, online, replay, save restore)
after both facts hold and before the first frame. Capture routes compose
without a shell and never commit, so they still label at HUD construction.
Switching language during a battle is the third case: `completeLanguage`
relabels the HUD it already has once the new language goes live. All three
call the same helper, which rereads the authored GAF and is idempotent.

`applyLanguage` polls the font request in the call that starts it: an embedded
build has the atlases merged by then, so a restored battle is composed under
the live language rather than under the previous one.

Capture routes (`--shot`, `--film`, `--shot-debris`) compose without a shell
and never load the settings block, so they activate `--language` themselves
before composing. Only the language is touched; display and effects stay the
capture's own so two runs of one script still match. A missing catalog
degrades to English with a notice rather than failing the capture.

### When the language has to be known

Ordinary text does not need the language early: the retail menus, the
`screenkit` screens and chat look each caption up at draw time, so a change
reaches them on the next frame.

One surface is written once and then stops following: the command bar's
button art, which `ReplaceCommandButtons` paints into GAF frames. Everything
else resolves its caption when it is drawn — the menus, the `screenkit`
screens, chat.

Unit, weapon and feature text is the other exception, and it no longer
depends on the timing at all. The passes that used to rewrite it into the
records (`ApplyUnitText`, `ApplyWeaponText`, `ApplyFeatureText`) are disabled,
so the text stays as the content has it. The rewrite would have to run again
for every language a session passes through — one loaded battle keeps one
catalog for its whole life — and it is not a lookup the draw path can
substitute, so switching it off was the honest option until the catalog
rebuild exists.

The button art could be deferred instead — the replacement rereads the
authored GAF from the VFS on every call and is idempotent, so it can run again
under a new language. Deferring it to the first draw would still leave the
same question at that point, and would add a re-bake plus the relayout of
anything measured from the old glyphs.

The language is therefore settled at the earliest point that owns it: the
settings block, in the call that loads it, with `--language` overriding for
one run, and the capture routes activating it for themselves. No surface then
depends on when it happens to be built.

What has to be early is the glyph request, not the choice. A browser host
fetches the optional atlases over the network and activates the language only
when they arrive, so requesting them in the call that selects the language is
what keeps a battle composed moments later — a restored save in particular —
from opening in the previous language and switching under the player. An
embedded build merges the atlases on that same call, where the ordering is
invisible either way.

## Choosing the language

- The `language` setting holds a language code, or nothing for English.
- `--language <code>` overrides it for one run.
- The Language card on the Game page changes the setting on Apply. Each
  language is named and described in its own words, so a player who cannot
  read the running language can still find theirs. Chinese is labelled in
  English until its optional glyphs are available.

## Adding a language

1. Add `internal/i18n/locales/<code>.json`, mapping the screen's English to
   the language. A partial catalog works: missing entries stay English.
2. Add the code and the language's own name for itself to `i18n.Languages`.
3. If the language needs letters the film faces lack, provide them as
   `tools/film-font-cyrillic` does for Cyrillic or in an optional atlas as
   `tools/film-font-cjk` does for Chinese. Keep the optional download paired
   with the browser host build (DESIGN_BROWSER_HOST §4 contract 7).

## Scope

Text Nanolathe draws with `screenkit` is translated wherever the catalog
has an entry for it. The Ukrainian catalog covers the Nanolathe screen; the
Chinese catalog also covers the unit viewer's own labels. Unit, weapon and
description text in the viewer stays as the content has it, independently of
catalog entries that happen to match it.

These stay as the game's files have them:
- the menus drawn in the original game's art;
- the battle interface's authored panels, its button art aside from the
  command bar's captions;
- unit names and descriptions;
- mission briefings.

Translating them needs glyphs in the game's GAF/FNT fonts, and the text
retail draws from `translate.tdf` and the GUI files. The command bar is the
one surface of the retained battle interface that carries a catalog entry
today (`ReplaceCommandButtons`, above); the rest of that interface needs the
same treatment before it can follow the language.
