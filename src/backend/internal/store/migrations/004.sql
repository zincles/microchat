-- store 先将旧图片写入数据目录，再执行这条迁移。
ALTER TABLE generated_images DROP COLUMN data;
