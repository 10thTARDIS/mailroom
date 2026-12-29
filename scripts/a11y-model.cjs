// SPDX-License-Identifier: AGPL-3.0-only

// A stand-in language model for the accessibility lane (scripts/a11y-e2e.sh). It speaks
// the one call Mailroom makes (POST /v1/chat/completions, streamed) and answers each
// kind of question with something fixed, so AI help can be used in a browser without a
// model. What it is asked is told by the words of the instructions
// (internal/assist/prompts.go); an instruction it doesn't know gets a 400.

const http = require("node:http");

/** The first sentence of the last message's own text, to quote. */
function sentence(mail) {
  const text = mail.slice(mail.lastIndexOf("<message ")).split("</message>")[0];
  const body = text.slice(text.search(/\n\s*\n/) + 1);
  const line = body.split("\n").map((l) => l.trim()).findLast((l) => /\p{L}{3}.*\p{L}{3}/u.test(l)) || "";
  return line.slice(0, 120);
}

function answer(system, user) {
  if (system.includes("Summarize the conversation")) return "- The writer sent a short note. [1]\n- Nothing is asked of you. [1]";
  if (system.includes("Find two things")) return JSON.stringify([sentence(user)]);
  if (system.includes("Translate the message")) return "A note\n\nThe text of the note, <b>translated</b>.";
  if (system.includes("three different short replies"))
    return JSON.stringify(["Thank you, that works for me.", "I am sorry, that does not suit me.", "Could you tell me a little more?"]);
  if (system.includes("You correct a text")) return user.replace(/<\/?text>/g, "").trim().replace(/\bteh\b/g, "the").replace(/\bare\b/g, "is");
  if (system.includes("into a search")) return '{"words": ["Grand"]}';
  return null;
}

http
  .createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      let text = null;
      try {
        const { messages } = JSON.parse(raw);
        const of = (role) => messages.filter((m) => m.role === role).map((m) => m.content).join("\n");
        text = answer(of("system"), of("user"));
      } catch (e) {
        console.log("bad request: " + e.message);
      }
      if (text === null) {
        res.writeHead(400).end();
        return;
      }
      res.writeHead(200, { "content-type": "text/event-stream" });
      const event = (v) => res.write("data: " + JSON.stringify(v) + "\n\n");
      event({ choices: [{ delta: { content: text }, finish_reason: null }] });
      event({ choices: [{ delta: {}, finish_reason: "stop" }] });
      event({ choices: [], usage: { total_tokens: 10 } });
      res.end("data: [DONE]\n\n");
    });
  })
  .listen(11434, () => console.log("ready"));
