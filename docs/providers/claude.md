# Claude

Stations with `provider: claude`, the default, run on Claude Code's CLI. For each agent turn, Schematicx runs `claude -p` on the machine where it runs, with the station's `model` passed as `--model`.

## Set up

1. [Install Claude Code](https://code.claude.com/docs/en/setup).
2. Sign in, as the user that runs Schematicx, in one of two ways:
   - **With a Claude account:** run `claude` and follow its login.
   - **With an API key:** set `ANTHROPIC_API_KEY` in the environment Schematicx starts in. Schematicx passes its environment on to `claude`.
3. Check it works: `claude -p "say ok" --tools Read,Grep,Glob` should answer from the same shell. When it says `unknown option '--tools'`, Claude Code is too old for Schematicx, which passes that option on every turn: run `claude update`.

## Terms and usage

Claude Code owns its login; Schematicx never reads, stores, refreshes or forwards it. When signed in with a Claude plan, `claude -p` draws from that plan's limits. With an API key, it uses Anthropic's usage-based API billing instead.

You run the agents on your own account, under Anthropic's [Consumer Terms](https://www.anthropic.com/legal/consumer-terms), [Commercial Terms](https://www.anthropic.com/legal/commercial-terms) and [Usage Policy](https://www.anthropic.com/legal/aup). Anthropic's current support articles can change this without a Schematicx release:

- [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference)
- [Use the Claude Agent SDK with your Claude plan](https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan)
- [Use Claude Code with your Pro, Max, or Ultra plan](https://support.claude.com/en/articles/11145838-use-claude-code-with-your-pro-max-or-ultra-plan)
- [Use Claude Code with your Team or Enterprise plan](https://support.claude.com/en/articles/11845131-use-claude-code-with-your-team-or-enterprise-plan)
- [Manage Claude Code costs](https://code.claude.com/docs/en/costs)

Claude and Claude Code are trademarks of Anthropic. Schematicx is not affiliated with Anthropic.
