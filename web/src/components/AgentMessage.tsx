import { useEffect, useMemo, useRef, useState } from "react";
import { ReplyBlocks, WHOLE, type ReplyView } from "../lib/markdown";
import { parseReply } from "../lib/replyTokens";
import { useReveal } from "../lib/useReveal";
import { Presence } from "./Presence";

// After the last word has faded in, wait before the status and the message box change.
const HOLD_MS = 550 + 1100;

interface Props {
  source: string;
  // The whole message is here; until then `source` is a prefix that is still growing.
  finished: boolean;
  // Decided when the message first mounts: text that was streaming reveals word by word, anything else shows at once.
  streamed: boolean;
  // Stops revealing where it is, for a reply that was cut short.
  halted?: boolean;
  // Called once the last word has fully resolved.
  onHandoff?: (() => void) | undefined;
}

// The same elements show the draft and the finished message, so nothing remounts or restyles when the stored text arrives.
export function AgentMessage({ source, finished, streamed, halted = false, onHandoff }: Props) {
  const [animated] = useState(streamed);
  const parsed = useMemo(() => parseReply(source, finished || !animated), [source, finished, animated]);
  const reveal = useReveal({ recv: parsed.total, finished, enabled: animated, halted });

  const settled = animated && finished && reveal.shown >= parsed.total;
  const cut = !animated || settled ? Infinity : reveal.shown;
  const view: ReplyView = animated ? { cut, total: parsed.total, animate: true, frozenU: reveal.still } : WHOLE;
  const writing = animated && !finished && !halted && cut === 0;

  const handoff = useRef(onHandoff);
  handoff.current = onHandoff;
  useEffect(() => {
    if (!settled) return;
    const timer = setTimeout(() => handoff.current?.(), document.hidden ? 0 : HOLD_MS);
    return () => clearTimeout(timer);
  }, [settled]);

  return (
    <div className="chat-agent" aria-hidden={animated && !finished ? true : undefined}>
      {writing && <Presence label="Writing" mode="breathe" className="tail" />}
      <div className="md">
        <ReplyBlocks parsed={parsed} view={view} />
      </div>
    </div>
  );
}
