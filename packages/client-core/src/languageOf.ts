// SPDX-License-Identifier: AGPL-3.0-only

// IS THIS TEXT IN A LANGUAGE THE PERSON DOES NOT READ? (#357)
//
// Decided here, without a language model: a question to one costs time and sends mail
// somewhere, so it is offered only where it helps. The answer is never shown as a
// fact about the message. It only decides whether "Translate" is offered, and when it
// is not clear, nothing is offered.

/** The languages a translation can be asked for (internal/assist, docs/api/assist.md). */
const TARGETS = new Set(
  "ar bg cs da de el en es et fi fr he hi hr hu id it ja ko lt lv nb nl pl pt ro ru sk sl sv th tr uk vi zh".split(" "),
);

/** The first part of a language tag, in the spelling the lists here use. */
function base(tag: string): string {
  const b = tag.toLowerCase().split("-")[0] ?? "";
  return b === "no" || b === "nn" ? "nb" : b === "iw" ? "he" : b === "in" ? "id" : b;
}

/** The first of these languages that a translation can be asked for, else English. */
export function translationTarget(tags: readonly string[]): string {
  return tags.map(base).find((b) => TARGETS.has(b)) ?? "en";
}

/** Common short words. A language is told by how many of its words are in a text. */
const COMMON: Record<string, string> = {
  en: "the and of to in is you that it for on are with as this be have from or your we not by at our will can",
  de: "der die und in den von zu das mit sich des auf für ist im dem nicht ein eine als auch wir sie ich ihre haben bitte",
  fr: "de la le et les des en un du une que est pour qui dans par plus pas au sur ne nous vous votre avec ce sont",
  es: "de la que el en y los del se las por un para con no una su al es lo como más pero sus le tu está hola gracias",
  pt: "de a que e do da em um para com não uma os no se na por mais as dos como mas ao ele das seu sua você está obrigado",
  it: "di che è la il un per non in una sono mi ho si lo ma le con del della gli da al questo come più anche grazie",
  nl: "de het een van en in is dat op te zijn met voor niet die er aan om ook als maar wij uw je we naar bij wordt",
  sv: "och att det i en jag är som på av för med inte den till har de ett om var vi du din från kan ska eller",
  da: "og i at det er en til på som de med han af for ikke der var den har jeg vi du din fra kan skal eller et hvad",
  nb: "og i at det er en til på som med for ikke av jeg den har vi du din fra kan skal eller et hva deg meg dere",
  fi: "ja on ei se että hän oli mutta ovat kun niin myös tai kuin joka sinun olet minä voit sekä jos ole tämä kiitos",
  pl: "i w na z do że się nie to jest o jak za od po ale przez dla czy już oraz są tym proszę możesz dziękujemy",
  cs: "a se na je v že to s z do o jako za by pro ale od které jsem jsme nebo podle byl aby prosím vás děkujeme",
  sk: "a sa na je v že to s z do o ako za by pre ale od ktoré som sme alebo podľa bol aby prosím vás ďakujeme",
  sl: "in je v na se da so za ki z ne pa tudi kot po o bi pri ali še vas smo hvala lahko samo bo",
  hr: "i je u na se da su za od koji ne s kao što ili bi po ali o smo vas hvala možete samo biti nije",
  hu: "a az és hogy nem is egy van ez de meg csak már volt ha vagy mint kell köszönjük önnek lehet el azt",
  ro: "și de la în a cu pe nu că este o un pentru din sau care mai să al sunt vă ca dar mulțumim dumneavoastră",
  tr: "ve bir bu için de da ile çok ne daha var olarak gibi olan sizin kadar değil ama veya en teşekkürler lütfen size",
  id: "yang dan di untuk dengan ini dari pada tidak adalah itu ke akan anda kami dalam atau bisa juga telah terima kasih silakan",
  vi: "và của là có cho không được với các một trong này người đã để những bạn chúng tôi từ khi cảm ơn vui lòng",
  et: "ja on ei et see oli ma ta kui ka oma või aga siis mis kes teie meie palun aitäh saab olen",
  lv: "un ir ar no uz par ka tas kas nav arī bet jūs mēs jūsu lai vai pie paldies lūdzu tiek kā",
  lt: "ir yra kad į ne su iš tai kaip bet jūs mes jūsų ar buvo per prie ačiū prašome dėl už taip",
};
const WORDS = new Map(Object.entries(COMMON).map(([lang, words]) => [lang, new Set(words.split(" "))]));

/** Languages told by their letters alone. */
const SCRIPTS: readonly [RegExp, (text: string) => string][] = [
  [/[\u3040-\u30ff]/g, () => "ja"],
  [/[\uac00-\ud7af]/g, () => "ko"],
  [/[\u4e00-\u9fff]/g, (s) => (/[\u3040-\u30ff]/.test(s) ? "ja" : "zh")],
  [/\p{Script=Cyrillic}/gu, (s) => (/[іїєґ]/i.test(s) ? "uk" : /[ыэё]/i.test(s) ? "ru" : /ъ/i.test(s) ? "bg" : "ru")],
  [/\p{Script=Greek}/gu, () => "el"],
  [/\p{Script=Arabic}/gu, (s) => (/[پچژگ]/.test(s) ? "fa" : "ar")],
  [/\p{Script=Hebrew}/gu, () => "he"],
  [/\p{Script=Thai}/gu, () => "th"],
  [/\p{Script=Devanagari}/gu, () => "hi"],
];

/** How much of a text is read, in characters. */
const ENOUGH = 6000;
const FEWEST_WORDS = 6;

/** True when the text is clearly in none of these languages. */
export function isForeign(text: string, reads: readonly string[]): boolean {
  const known = new Set(reads.map(base));
  // Addresses and links are in no language.
  const s = text.slice(0, ENOUGH).replace(/\S*(?:@|:\/\/|www\.)\S*/gi, " ");
  const letters = s.match(/\p{L}/gu)?.length ?? 0;
  if (letters === 0) return false;
  for (const [script, lang] of SCRIPTS) {
    // A third of the letters: a Japanese text has many that are not kana, and one name
    // in other letters says nothing.
    const n = s.match(script)?.length ?? 0;
    if (n >= 8 && n * 3 >= letters) return !known.has(lang(s));
  }
  const words = s.toLowerCase().match(/\p{L}+/gu) ?? [];
  if (words.length < FEWEST_WORDS) return false;
  const share = (lang: string): number => {
    const common = WORDS.get(lang);
    return common ? words.filter((w) => common.has(w)).length / words.length : 0;
  };
  // Someone who reads a language with no list here could be reading this text.
  if ([...known].some((k) => !WORDS.has(k) && !TARGETS.has(k))) return false;
  const best = Math.max(...[...WORDS.keys()].filter((l) => !known.has(l)).map(share));
  const read = Math.max(0, ...[...known].map(share));
  return best >= 0.15 && best >= read * 2;
}
