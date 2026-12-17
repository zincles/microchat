// 左栏功能清单：唯一的前端显示顺序与文案。后端只校验与持久化 id 集合。
// 关闭后的功能不再出现在左栏；至少保留一个。
export const FEATURES = [
  { id: "chat", label: "对话", description: "对话与会话记录" },
  { id: "image", label: "生图", description: "生图任务与图库" },
  { id: "project", label: "项目", description: "Runner 设备、工作区与本机会话" },
  { id: "claw", label: "Claw", description: "常驻助手：独立工作区、定时唤醒与外部入口" },
] as const;

export type FeatureId = typeof FEATURES[number]["id"];
export const FEATURE_IDS: FeatureId[] = FEATURES.map((feature) => feature.id);

export function featureLabel(id: FeatureId): string {
  return FEATURES.find((feature) => feature.id === id)?.label ?? id;
}

export function featureEnabledFrom(
  prefs: { features?: { disabled?: string[] } } | null | undefined,
  id: FeatureId,
): boolean {
  return !(prefs?.features?.disabled ?? []).includes(id);
}
