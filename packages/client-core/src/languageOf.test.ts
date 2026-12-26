// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { isForeign, translationTarget } from "./languageOf";

const SAMPLES: Record<string, string> = {
  en: "The pool will be closed on Monday for repairs. Please use the entrance by the car park, and let us know if you have any questions.",
  de: "Das Schwimmbad bleibt am Montag wegen Reparaturen geschlossen. Bitte nutzen Sie den Eingang am Parkplatz und sagen Sie uns, wenn Sie Fragen haben.",
  fr: "La piscine sera fermée lundi pour des travaux. Merci de passer par l'entrée du parking et de nous dire si vous avez des questions.",
  es: "La piscina estará cerrada el lunes por reparaciones. Por favor, use la entrada del aparcamiento y díganos si tiene alguna pregunta.",
  pt: "A piscina estará fechada na segunda-feira para reparos. Por favor, use a entrada do estacionamento e avise se você tem alguma dúvida.",
  it: "La piscina sarà chiusa lunedì per lavori. Si prega di usare l'ingresso del parcheggio e di farci sapere se ci sono domande.",
  nl: "Het zwembad is op maandag gesloten voor onderhoud. Gebruik de ingang bij de parkeerplaats en laat het ons weten als je vragen hebt.",
  sv: "Simhallen är stängd på måndag för reparationer. Använd ingången vid parkeringen och hör av dig till oss om du har några frågor.",
  da: "Svømmehallen er lukket på mandag for reparationer. Brug indgangen ved parkeringspladsen, og skriv til os, hvis du har spørgsmål.",
  fi: "Uimahalli on suljettu maanantaina korjausten vuoksi. Käytä parkkipaikan sisäänkäyntiä ja kerro meille, jos sinulla on kysymyksiä, niin se on helppo hoitaa.",
  pl: "Basen będzie zamknięty w poniedziałek z powodu remontu. Proszę wejść od strony parkingu i dać nam znać, czy są pytania do nas.",
  tr: "Havuz pazartesi günü onarım için kapalı olacak. Lütfen otopark girişini kullanın ve bir sorunuz var ise bize yazın, bu bizim için çok önemli.",
  ru: "Бассейн будет закрыт в понедельник на ремонт. Пожалуйста, входите со стороны парковки.",
  uk: "Басейн буде зачинено в понеділок на ремонт. Будь ласка, заходьте з боку стоянки, її відкрито.",
  el: "Η πισίνα θα είναι κλειστή τη Δευτέρα για επισκευές.",
  ja: "月曜日は修理のためプールを休業します。駐車場側の入口をご利用ください。",
  zh: "游泳池星期一因维修关闭。请使用停车场旁边的入口。",
  ko: "월요일에는 수리 때문에 수영장이 문을 닫습니다. 주차장 쪽 입구를 이용해 주세요.",
};

describe("isForeign", () => {
  for (const [lang, text] of Object.entries(SAMPLES)) {
    it(`offers a translation of ${lang} only to someone who doesn't read it`, () => {
      expect(isForeign(text, [lang])).toBe(false);
      expect(isForeign(text, [`${lang}-XX`, "en"])).toBe(false);
      expect(isForeign(text, [lang === "en" ? "de" : "en"])).toBe(true);
    });
  }

  it("says nothing about a text that is too short, or in no language", () => {
    for (const s of ["", "ok", "Danke!", "4711 2026-03-01 12:00", "https://de.example.com/das/ist/der/weg und@example.com"])
      expect(isForeign(s, ["en"]), s).toBe(false);
  });
  it("is not taken in by a name or a few words from another language", () => {
    expect(isForeign(`${SAMPLES.en} Дмитрий Иванович Петров`, ["en"])).toBe(false);
    expect(isForeign(`${SAMPLES.en} Mit freundlichen Grüßen, der Vorstand und die Verwaltung`, ["en"])).toBe(false);
  });
  it("offers nothing to a reader of a language it can't tell", () => {
    expect(isForeign(SAMPLES.es!, ["ca"])).toBe(false);
    expect(isForeign(SAMPLES.ja!, ["ca"])).toBe(true);
  });
});

it("translates into the first language there is a translation for", () => {
  expect(translationTarget(["ca-ES", "es-MX", "en"])).toBe("es");
  expect(translationTarget(["no"])).toBe("nb");
  expect(translationTarget([])).toBe("en");
});
