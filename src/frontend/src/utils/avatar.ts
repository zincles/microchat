import type { AgentAvatarInput } from "../api/types.ts";

// 头像显示的唯一口径：emoji / 图片 / 名称首字。颜色只由稳定的 id 决定，
// 同一条智能体在菜单、设置列表和编辑器里保持一致。
export function avatarInitial(label?: string | null): string {
  return Array.from(String(label ?? "").trim())[0] ?? "?";
}

export function avatarColor(seed?: string | null): string {
  let hue = 0;
  for (const char of String(seed ?? "")) {
    hue = (hue * 31 + (char.codePointAt(0) ?? 0)) % 360;
  }
  return `hsl(${hue} 42% 46%)`;
}

export function avatarGlyphs(value?: string | null): string[] {
  const text = String(value ?? "").trim();
  if (!text) return [];
  const Segmenter = Intl.Segmenter;
  if (typeof Segmenter === "function") {
    const segmenter = new Segmenter(undefined, { granularity: "grapheme" });
    return Array.from(segmenter.segment(text), (part) => part.segment);
  }
  return Array.from(text);
}

export function avatarText(avatar?: AgentAvatarInput | null, label?: string | null): string {
  if (avatar?.kind === "emoji") {
    const emoji = String(avatar.emoji ?? "").trim();
    if (emoji) return emoji;
  }
  return avatarInitial(label);
}

export function avatarImageSrc(
  avatar?: AgentAvatarInput | null,
  urlFor?: (id: string) => string,
): string {
  if (avatar?.kind !== "image") return "";
  const data = String(avatar.image_data ?? "").trim();
  if (data) return data;
  const id = String(avatar.image_id ?? "").trim();
  return id && urlFor ? urlFor(id) : "";
}

// 上传图标先裁成方形并压到 256px；服务端只接受小图，
// 这样 agents.json 只存 image_id，图片本体落在 data/agent-avatars/。
async function resizeAvatarBlob(blob: Blob): Promise<string> {
  if (!blob.type.startsWith("image/")) throw new Error("请选择图片文件");
  if (blob.size > 10 * 1024 * 1024) throw new Error("图片太大（上限 10MB）");
  if (typeof createImageBitmap !== "function") throw new Error("当前浏览器不支持图片处理");
  const bitmap = await createImageBitmap(blob);
  try {
    const side = Math.min(bitmap.width, bitmap.height);
    if (!side) throw new Error("图片没有可用的像素");
    const target = 256;
    const canvas = document.createElement("canvas");
    canvas.width = target;
    canvas.height = target;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("浏览器不支持图片处理");
    context.imageSmoothingEnabled = true;
    context.imageSmoothingQuality = "high";
    context.drawImage(
      bitmap,
      (bitmap.width - side) / 2,
      (bitmap.height - side) / 2,
      side,
      side,
      0,
      0,
      target,
      target,
    );
    return canvas.toDataURL("image/webp", 0.9);
  } finally {
    bitmap.close();
  }
}

export function resizeAvatarFile(file: File): Promise<string> {
  return resizeAvatarBlob(file);
}

// 角色卡 PNG 的头像由后端以 data URL 带回；走同一条裁剪管线，别把原图塞进 agents.json。
export async function resizeAvatarDataUrl(dataUrl: string): Promise<string> {
  const response = await fetch(dataUrl);
  if (!response.ok) throw new Error("头像读取失败");
  return resizeAvatarBlob(await response.blob());
}
