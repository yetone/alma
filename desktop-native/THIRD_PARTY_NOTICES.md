# Third-party notices

Alma's native desktop app bundles the following third-party assets.

## Twemoji graphics

Emoji graphics in `internal/app/pol_twemoji/` are from Twemoji v17.0.3
(https://github.com/jdecked/twemoji, the maintained fork of
https://github.com/twitter/twemoji), Copyright (c) 2022–present Jason Sofonia
& Justine De Caires, Copyright (c) 2014–2021 Twitter and other contributors.

- Graphics are licensed under CC-BY 4.0: https://creativecommons.org/licenses/by/4.0/
  (see `internal/app/pol_twemoji/LICENSE-GRAPHICS`).
- Code is licensed under the MIT License (see `internal/app/pol_twemoji/LICENSE`).

## PDF.js, Mammoth, Mermaid

`internal/app/ap_assets/` bundles PDF.js (Apache-2.0, Mozilla Foundation),
mammoth.js (BSD-2-Clause, Michael Williamson) and Mermaid (MIT, Knut Sveidqvist
and contributors), the same builds the Electron app ships.

The packed CMaps in `internal/app/ap_assets/cmaps/` come from
`pdfjs-dist` 5.4.296, Copyright 1990–2009 Adobe Systems Incorporated.
See [the CMap license](internal/app/ap_assets/cmaps/LICENSE).

## Strudel

`internal/app/gwlive_strudel/` bundles the browser build of Strudel
(`@strudel/web` 1.3.0, https://codeberg.org/uzu/strudel), Copyright (c) Strudel
contributors, the same build the Electron app ships for Live Coding. It is
licensed under the GNU Affero General Public License v3.0 or later
(AGPL-3.0-or-later): https://www.gnu.org/licenses/agpl-3.0.html. Its source is
available at https://codeberg.org/uzu/strudel.

## beautiful-mermaid, elkjs, entities

`internal/app/m2_bm.js.gz` bundles, built from `internal/app/m2_bm_entry.ts`,
the same packages the Electron app ships for Mermaid diagrams:

- beautiful-mermaid 1.1.3 (https://github.com/lukilabs/beautiful-mermaid),
  Copyright (c) 2026 Craft Docs, MIT License.
- elkjs 0.11.1 (https://github.com/kieler/elkjs), the Eclipse Layout Kernel,
  Copyright (c) Kiel University and others, licensed under the Eclipse Public
  License 2.0 (EPL-2.0): https://www.eclipse.org/legal/epl-2.0/. Its source is
  available at https://github.com/kieler/elkjs.
- entities 7.0.1 (https://github.com/fb55/entities), Copyright (c) Felix
  Böhm, BSD-2-Clause License.

## goja and its dependencies

The app runs that bundle with goja (https://github.com/dop251/goja),
Copyright (c) 2016 Dmitry Panov and, for the parts derived from otto,
Copyright (c) 2012 Robert Krimen, MIT License. It links in:

- regexp2 (https://github.com/dlclark/regexp2), Copyright (c) Doug Clark,
  MIT License.
- sourcemap (https://github.com/go-sourcemap/sourcemap), Copyright (c) 2016
  The github.com/go-sourcemap/sourcemap Contributors, BSD-2-Clause License.
- pprof's profile package (https://github.com/google/pprof), Copyright Google
  Inc., Apache License 2.0: https://www.apache.org/licenses/LICENSE-2.0.

## pion/opus (sound of a remote screen)

The app decodes a remote computer's sound with pion/opus
(https://github.com/pion/opus), Copyright (c) The Pion community, MIT License.
Parts of it come from the Opus reference code, Copyright (c) 2007-2008 CSIRO,
2007-2010 Xiph.Org Foundation, 2008 Gregory Maxwell, 2006-2011 Skype Limited,
2003-2004 Mark Borgerding, BSD-2-Clause and BSD-3-Clause Licenses; the texts are
in the module's `LICENSES/` folder.

## ICU cjdict (terminal word selection)

`internal/app/z6w_cjdict.bin` is ICU's `cjdict.txt` word list
(https://github.com/unicode-org/icu, `icu4c/source/data/brkitr/dictionaries/`),
re-encoded by `scripts/z6w_gencjdict.py`; `internal/app/z6w_extpict_gen.go` is
generated from the Unicode Character Database's `emoji-data.txt`.

- Copyright (C) 2016 and later: Unicode, Inc. and others, under the Unicode
  License (https://www.unicode.org/copyright.html).
- The word list was originally developed by the Chromium project, Copyright
  (C) 2006-2015 Google Inc., International Business Machines Corporation and
  others, under the BSD license; CC-CEDICT words were removed.
- It is derived from Libtabe (Copyright (c) 1999 Computer Systems and
  Communication Lab, Academia Sinica; Copyright 1996 Chih-Hao Tsai; BSD-style)
  and IPADIC (Copyright 2000-2003 Nara Institute of Science and Technology;
  ICOT Free Software terms, including its NO WARRANTY section).

The full notices, as they appear in the data file's header, are in
`internal/app/z6w_cjdict_LICENSE.txt`.
