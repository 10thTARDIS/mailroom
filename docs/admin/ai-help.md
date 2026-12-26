<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# AI help

AI help asks a language model about a person's mail, when that person presses a button for it.
It is optional: Mailroom is complete without it. **It is off until you set up a language model**,
and until then nothing about it is shown to anyone. The design is in
[ADR-068](../adr/ADR-068-optional-ai-tier-boundaries.md).

This is not the way to connect an AI tool of your own. For that, see [MCP tools](../mcp.md).

## Who decides what

| Who | Decides |
|---|---|
| You | Which language models there are, where they are, and how much each person may use |
| Each person | Whether to use AI help, and with which of those models |

You can't turn it on for somebody else. For a model at an outside company, each person first
agrees to that company's host and that model by name. If you change either, their agreement no
longer counts and they are asked again.

## Before you start

- **Mail text goes to the model.** With a model on your own network it stays there. An outside
  company gets the whole text of each message a person asks about, can keep it, and Mailroom can't
  call it back.
- **What is never sent:** mail that arrived encrypted, attachments, mail in Junk, text a message
  hides (where Mailroom can tell), contacts, settings, and the full address of a link (only the website's name goes).
- **Answers can be wrong**, and a message can be written to mislead a model. Mailroom shows answers
  as plain text and never acts on them.
- A model without a graphics card can be slow. Try yours with `ai-help-report --ask` below.

## Set it up

1. Write a file with your models, for example `deploy/secrets/ai-providers.json`:

   ```json
   {
     "providers": [
       {
         "name": "Model on our server",
         "url": "http://ollama:11434/v1",
         "model": "example-model",
         "local": true
       },
       {
         "name": "Example AI",
         "url": "https://api.example.com/v1",
         "model": "example-large",
         "api_key_file": "/run/secrets/example_ai_key"
       }
     ]
   }
   ```

2. Mount it, and any key file, into the `mailroom` container with a compose override:

   ```yaml
   services:
     mailroom:
       secrets: [mailroom_ai_providers, example_ai_key]
   secrets:
     mailroom_ai_providers:
       file: ./secrets/ai-providers.json
     example_ai_key:
       file: ./secrets/example-ai-key
   ```

3. Set `MAILROOM_AI_PROVIDERS_FILE=/run/secrets/mailroom_ai_providers` in `deploy/.env`, and restart
   the server.
4. Check it. `--ask` sends each model one fixed sentence with no mail in it:

   ```
   docker compose -f deploy/compose.yml exec mailroom /mailroom-admin ai-help-report --ask
   ```

To see how good a model's answers are, run [`ai-help-measure`](admin-cli.md#ai-help-measure). It asks
several hundred questions about invented mail, so choose a time when nobody needs the model.

People then find **AI help** in Settings, under Privacy and security.

A mistake in the file, such as an unknown setting or a missing key file, stops the server at
startup and says what is wrong.

### Settings of a model

| Setting | Default | Meaning |
|---|---|---|
| `name` | required | What people see and choose. Changing it turns AI help off for those who chose it. |
| `url` | required | The base address of an OpenAI-compatible API. `/chat/completions` is added to it. Ollama, vLLM and llama.cpp offer one, and so do most companies. |
| `model` | required | The model's name, as the API knows it. |
| `local` | `false` | `true` says that it runs on your own network and passes nothing on. |
| `api_key_file` | none | A file that holds the key. |
| `context_tokens` | 8192 | How much the model reads at once, answer included. From 2,048. Set it no higher than the model server is set to, or the start of long mail is lost without a word. |
| `max_answer_tokens` | 1024 | The longest answer. At most half of `context_tokens`. |
| `timeout_seconds` | 120 | How long one answer may take, up to 900. |
| `max_completion_tokens` | `false` | `true` for a company's newer models that refuse a request with `max_tokens`. |
| `extra` | none | Settings only some servers have, added to each request. Allowed: `chat_template_kwargs`, `min_p`, `reasoning`, `reasoning_effort`, `seed`, `temperature`, `think`, `thinking`, `top_k`, `top_p` and `verbosity`. |

**A model that thinks first** spends its answer on that. If `ai-help-report --ask` says the answer was
empty, turn thinking off or raise `max_answer_tokens`. With llama.cpp and vLLM, for many models:

```json
"extra": { "chat_template_kwargs": { "enable_thinking": false } }
```

### What `local` means

**Mailroom can't see what is behind the address.** If a program on your network passes questions on
to a company, leave `local` out, so that people are told and asked.

Mailroom holds a model to what you declared, each time it connects:

- a `local` one must have a private address (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7, or
  this machine). If its name starts to lead to a public address, no mail goes there;
- any other must have a public address and use `https`.

It never follows a redirect.

## Limits

- `MAILROOM_AI_DAILY_TOKENS` (default 100000) is what each person may use in any 24 hours, question
  and answer together. `0` turns AI help off. The most a question can use is set aside before it is
  sent, and replaced with what the model reports. If it reports nothing, the full amount counts.
- `MAILROOM_AI_MAX_CALLS` (default 2) is how many questions the whole server sends at once. Others
  wait. Each person has one at a time.

Mail keeps arriving while a model is busy: the two don't share a queue. But a model on the same
machine takes processor time from everything else there.

## What is recorded

Each question is in the person's Activity: the model, whether it is an outside company's, how many
messages' text was sent, the tokens and how it ended. What was asked and answered is not recorded
there or in the server's log, and answers are not kept.

## Turn it off

Remove `MAILROOM_AI_PROVIDERS_FILE` and restart. To stop using one company, take its entry out of the
file and restart. People who had chosen it have AI help off.
