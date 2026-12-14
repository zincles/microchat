import { strict as assert } from "node:assert";
import { test } from "node:test";
import { avatarGlyphs, avatarInitial, avatarImageSrc, avatarText } from "../src/utils/avatar.ts";

test("头像回退：名称首字；显式 emoji 优先", () => {
  assert.equal(avatarInitial("数学助手"), "数");
  assert.equal(avatarInitial("  "), "?");
  assert.equal(avatarText(null, "搜索助手"), "搜");
  assert.equal(avatarText({ kind: "emoji", emoji: "🧮" }, "数学助手"), "🧮");
  assert.equal(avatarText({ kind: "image", image_id: "x" }, "数学助手"), "数");
});

test("Emoji 字素：ZWJ 家庭和肤色修饰算一个", () => {
  assert.equal(avatarGlyphs("🧮").length, 1);
  assert.equal(avatarGlyphs("👨‍👩‍👧").length, 1);
  assert.equal(avatarGlyphs("👍🏽").length, 1);
  assert.equal(avatarGlyphs("🧮🔍").length, 2);
});

test("图片头像地址：上传中的 data URL 优先，否则用 image_id", () => {
  const url = (id: string) => `/api/v1/agent-avatars/${id}`;
  assert.equal(avatarImageSrc({ kind: "image", image_id: "a" }, url), "/api/v1/agent-avatars/a");
  assert.equal(
    avatarImageSrc({ kind: "image", image_id: "a", image_data: "data:image/png;base64,xx" }, url),
    "data:image/png;base64,xx",
  );
  assert.equal(avatarImageSrc({ kind: "emoji", emoji: "🧮" }, url), "");
  assert.equal(avatarImageSrc(null, url), "");
});
