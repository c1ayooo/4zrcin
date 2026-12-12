import { useState } from "react";
import { Badge, Button, Callout } from "@cyber/ui";
import { api, ApiError } from "@/lib/api";
import { fmtAgo, fmtInt, fmtTime } from "@/lib/format";
import type { PlannerRound } from "@/lib/types";

/**
 * 最近一轮规划的正文：触发来源、理由、登记/丢弃的意图、模型与 token、失败原因，
 * 以及操作员手动的「规划并派发」。图谱的 planner 卡把它放进可收起的 body，
 * 会话页把同一份内容放进右栏——两处说法与数据一致，只有外壳不同。
 */
export function PlannerRoundBody({
  round,
  onRefresh,
}: {
  round?: PlannerRound;
  onRefresh: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const planned = Boolean(round?.at);
  const count = round?.intents?.length ?? 0;

  const runRound = async () => {
    setBusy(true);
    setError("");
    try {
      await api.plan(true);
      onRefresh();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-2">
      <div className="flex items-center gap-1.5 text-meta text-ink-3">
        <span className="zrcin-nums font-mono" title={planned ? fmtTime(round!.at) : undefined}>
          {planned ? fmtAgo(round!.at) : "还没有规划轮"}
        </span>
        {round?.trigger && (
          <Badge variant="outline" size="sm" className="shrink-0">
            {round.trigger === "auto" ? "自动" : "操作员"}
          </Badge>
        )}
        {round?.model && (
          <span className="ml-auto min-w-0 truncate normal-case tracking-normal">{round.model}</span>
        )}
        {typeof round?.tokens === "number" && round.tokens > 0 && (
          <span className="zrcin-nums shrink-0 font-mono">{fmtInt(round.tokens)} tok</span>
        )}
      </div>

      {round?.reason && (
        <p className="zrcin-break text-caption text-ink-2" title={round.reason}>
          {round.reason}
        </p>
      )}

      {count > 0 && (
        <div className="space-y-1 border-t border-hairline pt-2">
          {round!.intents!.map((intent) => (
            <div key={intent.id} className="flex items-center gap-1.5 text-meta">
              <span
                className={`h-1 w-1 shrink-0 rounded-full ${intent.run_id ? "bg-success" : "bg-ink-3"}`}
                aria-hidden="true"
              />
              <span className="truncate text-ink-2" title={intent.title}>
                {intent.title}
              </span>
              <Badge variant="outline" size="sm" className="ml-auto shrink-0">
                {intent.run_id ? "已派发" : "待派发"}
              </Badge>
            </div>
          ))}
        </div>
      )}

      {round?.dropped && round.dropped.length > 0 && (
        <div className="space-y-1 border-t border-hairline pt-2">
          {round.dropped.map((drop) => (
            <div key={`${drop.title}-${drop.reason}`} className="text-meta text-ink-3">
              <span className="zrcin-break block truncate text-ink-2" title={drop.title}>
                {drop.title}
              </span>
              <span className="zrcin-break block text-caution" title={drop.reason}>
                {drop.reason}
              </span>
            </div>
          ))}
        </div>
      )}

      {round?.error && <Callout tone="destructive">{round.error}</Callout>}
      {error && <Callout tone="destructive">{error}</Callout>}

      <div className="flex items-center gap-2 border-t border-hairline pt-2">
        <Button
          size="xs"
          variant="outline"
          loading={busy}
          loadingLabel="规划中…"
          onClick={() => void runRound()}
        >
          规划并派发
        </Button>
      </div>
    </div>
  );
}
