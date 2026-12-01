ALTER TABLE generated_images ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
UPDATE generated_images SET group_id = id;
CREATE INDEX generated_images_by_group ON generated_images(group_id, id DESC);
