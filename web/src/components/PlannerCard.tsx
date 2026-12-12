import { useEffect, useId, useRef, useState } from "react";
import { ListChecks } from "lucide-react";
import { Badge, DisclosureCard } from "@cyber/ui";
import { fmtInt } from "@/lib/format";
import { useSessionState } from "@/lib/session-state";
import type { BoardResponse } from "@/lib/types";
import { PlannerRoundBody } from "./PlannerRoundBody";

/**
 * The planner's card: the latest planning round as the board reports it —
 * when it ran, who triggered it, why it proposed what it proposed, what it
 * dropped and what it spent. Before this the reason lived only in the
 * control-plane log: the operator could see the registered intents but not why
 * a round proposed nothing, so an idle planner was indistinguishable from a
 * broken one.
 *
 * It sits directly under the commander card in the map's bottom-left stack and
 * reads the same board the graph polls — no extra request. The one action is
 * the explicit "规划并派发" round; registration and dispatch stay the
 * planner's own decision, the button only asks for a round now.
 */
export function PlannerCard({
  board,
  compact = false,
  onRefresh,
}: {
  board?: BoardResponse;
  compact?: boolean;
  onRefresh: () => void;
}) {
  const [open, setOpen] = useSessionState(
    compact ? "plannerOpenCompact" : "plannerOpen",
    false,
  );
  const bodyID = useId();
  const revealed = useRef(false);

  // The card sits last in a bottom-anchored scroll column, so an expanded body
  // would otherwise open below the stack's visible area. Scroll it into view
  // after the body mounts (the same reason the map's stack scrolls at all).
  const reveal = () => {
    if (typeof document === "undefined") return;
    const scroll = () => {
      document.getElementById(bodyID)?.scrollIntoView?.({ block: "nearest" });
    };
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(scroll);
    else scroll();
  };

  // A card restored open (same tab, after a reload) hits the same trap: the
  // stack keeps scrollTop 0, so the body mounts below its visible area. Reveal
  // it once on mount as well; user toggles mark it revealed themselves. The
  // round arrives with the first board poll, so wait for it — on mount the
  // card renders null and there is no body to scroll to yet.
  const round = board?.planner;
  const hasRound = Boolean(round);
  useEffect(() => {
    if (!open || !hasRound || revealed.current) return;
    revealed.current = true;
    reveal();
  }, [open, hasRound]);

  if (!round) return null;

  const toggle = (next: boolean) => {
    setOpen(next);
    revealed.current = true;
    if (next) reveal();
  };

  const planned = Boolean(round.at);
  const count = round.intents?.length ?? 0;
  const badge = round.error ? "失败" : planned ? `${fmtInt(count)} 条` : "未规划";
  const badgeTone = round.error ? "text-caution" : planned && count > 0 ? "text-success" : "text-ink-3";

  return (
    <DisclosureCard
      className="w-full shrink-0 rounded-xl border-hairline bg-card shadow-lifted"
      headerClassName="min-h-10 gap-2 px-3 py-1.5 hover:bg-surface-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
      header={
        <>
          <ListChecks className="h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
          <span className="zrcin-section-title">planner</span>
          <Badge variant="outline" className="zrcin-nums ml-auto min-w-0">
            <span
              className={`size-1.5 shrink-0 rounded-full ${
                round.error ? "bg-caution" : planned && count > 0 ? "bg-success" : "bg-ink-3"
              }`}
              aria-hidden="true"
            />
            <span className={`truncate ${badgeTone}`}>{badge}</span>
          </Badge>
        </>
      }
      bodyID={bodyID}
      title={open ? "收起 planner 规划轮" : "展开 planner 规划轮"}
      expanded={open}
      onToggle={toggle}
      bodyClassName="zrcin-scroll zrcin-planner-body space-y-2 overflow-y-auto border-t border-hairline px-3 py-2"
    >
      <PlannerRoundBody round={round} onRefresh={onRefresh} />
    </DisclosureCard>
  );
}
