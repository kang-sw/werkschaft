/** Localized singular/plural activity badge labels across all 11 supported locales. */
export const activityStrings: Record<string, readonly string[]> = {
  ko: ["서브에이전트 1개", "서브에이전트 {0}개", "백그라운드 작업 1개", "백그라운드 작업 {0}개"],
  en: ["1 subagent", "{0} subagents", "1 background task", "{0} background tasks"],
  de: ["1 Subagent", "{0} Subagenten", "1 Hintergrundaufgabe", "{0} Hintergrundaufgaben"],
  es: ["1 subagente", "{0} subagentes", "1 tarea en segundo plano", "{0} tareas en segundo plano"],
  fr: ["1 sous-agent", "{0} sous-agents", "1 tâche en arrière-plan", "{0} tâches en arrière-plan"],
  it: ["1 subagente", "{0} subagenti", "1 attività in background", "{0} attività in background"],
  ja: ["サブエージェント 1 件", "サブエージェント {0} 件", "バックグラウンドタスク 1 件", "バックグラウンドタスク {0} 件"],
  "pt-br": ["1 subagente", "{0} subagentes", "1 tarefa em segundo plano", "{0} tarefas em segundo plano"],
  ru: ["1 субагент", "субагентов: {0}", "1 фоновая задача", "фоновых задач: {0}"],
  "zh-hans": ["1 个子智能体", "{0} 个子智能体", "1 个后台任务", "{0} 个后台任务"],
  "zh-hant": ["1 個子代理程式", "{0} 個子代理程式", "1 個背景工作", "{0} 個背景工作"],
};

export type ActivityKind = "subagents" | "bgtasks";

/** Formats a singular or plural activity label using the active translator. */
export function formatActivityLabel(t: (key: string) => string, kind: ActivityKind, count: number): string {
  if (count === 1) return t(kind === "subagents" ? "서브에이전트 1개" : "백그라운드 작업 1개");
  return t(kind === "subagents" ? "서브에이전트 {0}개" : "백그라운드 작업 {0}개").replace("{0}", String(count));
}
