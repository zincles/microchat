import type { RunnerMessage } from "../api/types.ts";

export interface RunnerHistoryPage {
  messages: RunnerMessage[];
  before?: string;
}

export function prependRunnerHistory(current: RunnerHistoryPage, older: RunnerHistoryPage): RunnerHistoryPage {
  const seen = new Set(current.messages.map(({ id }) => id));
  const added = older.messages.filter(({ id }) => !seen.has(id));
  return {
    messages: added.length ? [...added, ...current.messages] : current.messages,
    before: older.before,
  };
}

export function mergeLatestRunnerHistory(current: RunnerHistoryPage, latest: RunnerHistoryPage): RunnerHistoryPage {
  const firstId = latest.messages[0]?.id;
  if (!current.messages.length || !firstId) return latest;
  const known = new Map(current.messages.map((message) => [message.id, message]));
  const start = current.messages.findIndex(({ id }) => id === firstId);
  const messages = latest.messages.map((message) => {
    const previous = known.get(message.id);
    return previous?.text === message.text && previous.role === message.role ? previous : message;
  });
  // 最新页和已读范围不相接时，沿它的游标追溯，不能把中间缺失的消息悄悄跳过去。
  return start < 0 ? { ...latest, messages } : {
    messages: start ? [...current.messages.slice(0, start), ...messages] : messages,
    before: current.before,
  };
}
