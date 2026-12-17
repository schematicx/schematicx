# Codex

Stations with `provider: codex` run on OpenAI's Codex CLI. For each agent turn, Schematicx runs `codex exec`, read-only, with the station's `model` passed as `--model`.

## Set up

1. [Install the Codex CLI](https://learn.chatgpt.com/docs/codex/cli).
2. Sign in as the user that runs Schematicx: run `codex login` and follow its sign-in with your ChatGPT account.
3. Check it works: `codex exec "say ok"` should answer from the same shell.

## Terms and usage

The Codex CLI owns its login; Schematicx never reads, stores, refreshes or forwards it. When signed in with a ChatGPT plan, `codex exec` draws from that plan's Codex limits.

You run the agents on your own account, under OpenAI's [Terms of Use](https://openai.com/policies/terms-of-use/) and [Usage Policies](https://openai.com/policies/usage-policies/). OpenAI's current help articles can change this without a Schematicx release:

- [Using your ChatGPT plan in other apps and sites](https://help.openai.com/en/articles/20001542-using-your-chatgpt-plan-in-other-apps-and-sites)

Codex and ChatGPT are trademarks of OpenAI. Schematicx is not affiliated with OpenAI.
