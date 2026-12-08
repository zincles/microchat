export type ImageFamily = "gpt-image" | "grok-image";
export type ImageSize = "auto" | "1024x1024" | "1536x1024" | "1024x1536";
export type ImageQuality = "auto" | "low" | "medium" | "high";
export type ImageResolution = "1k" | "2k";

export interface CreateImageRequest {
  family: ImageFamily;
  provider: string;
  model: string;
  prompt: string;
  size?: ImageSize;
  aspect_ratio?: string;
  resolution?: ImageResolution;
  quality: ImageQuality;
  source_image_id?: string;
}

export interface ImageJob extends CreateImageRequest {
  id: string;
  group_id: string;
  status: "running" | "done" | "failed" | "canceled";
  created_at: number;
  duration_ms?: number;
  task_id?: string;
  error?: string;
}

export interface ImagePage {
  entries: ImageJob[];
  next_before?: string;
}
