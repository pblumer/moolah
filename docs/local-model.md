# Category suggestions from a local language model

A language model that runs on your computer, for example in [Ollama](https://ollama.com), can suggest a category for a transaction that has none. It is off unless the owner of a space switches it on ([ADR-0015](adr/0015-agents-and-mcp.md)).

## Switch it on

1. Start the model, for example `ollama run llama3.2`.
2. In the program, open **Space**, and under **Category suggestions from a language model** enter the address `http://127.0.0.1:11434` and the name of the model, `llama3.2`. Only addresses on this computer (127.0.0.1) are accepted.
3. Under **Without a category**, **Ask the model** appears next to each transaction without a suggestion.

Any program that offers the chat interface `/v1/chat/completions` works, such as Ollama, llama.cpp or LM Studio.

## What is sent

Only when someone asks, and only about that transaction: its date, amount, currency, counterparty and text, and the names of the open categories of its kind (expenses or income) in this space. No IDs, no account names, nothing of other spaces. The request goes to 127.0.0.1 and nowhere else: not through a proxy, and not after a redirect. Each question is recorded in the audit trail, without its content.

## What counts

The model must answer with the number of one of the categories it was sent. Anything else is ignored, including instructions, other names and long texts. Its answer only preselects the category; nothing is booked until a person saves it, as with every other suggestion. A model that is missing, answers late (after 30 seconds) or answers with more than 64 KiB changes nothing.
