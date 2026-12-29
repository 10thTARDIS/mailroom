# SPDX-License-Identifier: AGPL-3.0-only
"""Writes the reference vectors and the small model the parity test uses.

    uv run --no-project --with model2vec==0.13.0 --with tokenizers==0.23.3 \
        python generate.py <folder with the full potion-base-8M> <this folder>

reference.json holds what model2vec itself gives for each text with the FULL model.
The small model has only the pieces of words those texts use. A piece that is left
out was never the longest match, so leaving it out changes no text's pieces.
"""
import json
import struct
import sys
from pathlib import Path

import model2vec
import numpy as np
import tokenizers

TEXTS = [
    "",
    "   \t\r\n ",
    "Your invoice for March is attached.",
    "Can we move dinner to 7:30pm on Friday? The restaurant couldn't seat us earlier.",
    "The plumber found the leak under the kitchen sink; repair costs $240.50 (incl. tax).",
    "Re: Fwd: [team] Q3 budget -- please review by EOD!!!",
    "https://www.example.com/orders/12345?utm_source=mail&id=A-9_b",
    "ada.lovelace@example.com wrote: > Thanks, that's perfect.",
    "Antidisestablishmentarianism and electroencephalographically",
    "x" * 100,
    "x" * 101 + " after a word that is too long",
    "Café résumé naïve façade ÅNGSTRÖM Zoë",
    "Cafe\u0301 re\u0301sume\u0301, written with separate accents",
    "Straße, İstanbul, ΟΔΥΣΣΕΥΣ, Ærøskøbing, Łódź",
    "会议改到星期五 and 東京 in one line",
    "日本語のメール、カタカナ",
    "Встреча переносится на пятницу",
    "party🎉 time 🎂 now👍🏽",
    "soft\u00adhyphen zero\u200bwidth\u200djoiner \ufeffmark",
    "bell\u0007 null\u0000 escape\u001b[31m vertical\u000btab form\u000cfeed",
    "private\ue000use un\u0378assigned \ufffd replaced",
    "no\u00a0break thin\u2009space line\u2028separator ideographic\u3000space",
    "“Quoted” – with—dashes… and ‘single’ ones",
    "ﬁne ﬂow Ⅷ ½ ² № ™ ａｂｃ",
    "[SEP] written [CLS]out [MASK]ed [PAD] [UNK] [sep] [",
    "1,234,567.89 +44 20 7946 0958 2026-12-25T10:00:00Z",
    "UPPER lower MiXeD snake_case camelCase kebab-case",
    "a\u0300\u0301\u0302\u0303 b\u0327 stacked marks",
    "مرحبا שלום สวัสดี नमस्ते",
    "I lent my cousin money for the move and she wants to pay it back in parts. " * 12,
]


def main(full: Path, out: Path) -> None:
    model = model2vec.StaticModel.from_pretrained(str(full))
    tok = tokenizers.Tokenizer.from_file(str(full / "tokenizer.json"))
    spec = json.loads((full / "tokenizer.json").read_text())
    unknown = spec["model"]["vocab"][spec["model"]["unk_token"]]
    used = {a["id"] for a in spec["added_tokens"]}
    pieces = []
    for t in TEXTS:
        enc = tok.encode(t, add_special_tokens=False)
        pieces.append([p for p, i in zip(enc.tokens, enc.ids) if i != unknown])
        used |= set(enc.ids)
    vectors = model.encode(TEXTS)
    (out / "reference.json").write_text(json.dumps({
        "model": "minishlab/potion-base-8M@bf8b056651a2c21b8d2565580b8569da283cab23",
        "made_with": f"model2vec {model2vec.__version__}, tokenizers {tokenizers.__version__}",
        "cases": [{"text": t, "pieces": p, "vector": [round(float(x), 5) for x in v]} for t, p, v in zip(TEXTS, pieces, vectors)],
    }, ensure_ascii=True, indent=None, separators=(",", ":")).replace('{"text"', '\n{"text"') + "\n")

    kept = sorted(used)
    names = {i: p for p, i in spec["model"]["vocab"].items()}
    spec["model"]["vocab"] = {names[i]: n for n, i in enumerate(kept)}
    for a in spec["added_tokens"]:
        a["id"] = kept.index(a["id"])
    (out / "tokenizer.json").write_text(json.dumps(spec, ensure_ascii=True, separators=(",", ":")) + "\n")
    rows = np.asarray(model.embedding, dtype="<f4")[kept]
    head = json.dumps({"embeddings": {"dtype": "F32", "shape": list(rows.shape), "data_offsets": [0, rows.nbytes]}}).encode()
    (out / "model.safetensors").write_bytes(struct.pack("<Q", len(head)) + head + rows.tobytes())


main(Path(sys.argv[1]), Path(sys.argv[2]))
