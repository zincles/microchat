package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 2026-11-02：`DefaultPrefs()` 曾把多格 `*bool` 指向同一个局部变量（`on` / `off`）。
// JSON 解码时它们互相改写 —— `command_menu:true` 会把 `payload_viz` 也改成 true，
// 后一行 `payload_viz:false` 又把它改回来；最终值取决于字段顺序。
// 表现就是"开关点不动、刷新就回去"（前端设置页实测到的）。
//
// 这条用**混合值**验：只要共用指针，`Preview=false` / `CommandMenu=true` 就至少错一格。
func TestPrefsBoolFieldsRoundTripIndependently(t *testing.T) {
	paths := Paths{DataDir: t.TempDir()}
	paths.ConfigDir = filepath.Join(paths.DataDir, "config")

	want := Prefs{
		Markdown:         MarkdownPrefs{Enabled: new(true)},
		Preview:          new(false),
		CommandMenu:      new(true),
		ChromeHide:       new(true),
		PayloadViz:       new(false),
		BarLeftHidden:    new(true),
		UpdateAutoRebase: new(true),
		LiquidGlass:      new(true),
	}
	if err := SavePrefs(paths, want); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}
	got, err := LoadPrefs(paths)
	if err != nil {
		t.Fatalf("LoadPrefs: %v", err)
	}

	check := func(name string, got *bool, want bool) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s 读回来是 nil", name)
		}
		if *got != want {
			t.Fatalf("%s 读回来是 %v，应为 %v（多格共用了同一个指针？）", name, *got, want)
		}
	}
	check("preview", got.Preview, false)
	check("command_menu", got.CommandMenu, true)
	check("chrome_hide", got.ChromeHide, true)
	check("payload_viz", got.PayloadViz, false)
	check("bar_left_hidden", got.BarLeftHidden, true)
	check("update_auto_rebase", got.UpdateAutoRebase, true)
	check("liquid_glass", got.LiquidGlass, true)
}

// 缺文件时返回的是默认值；而且这些默认值的指针必须彼此独立 ——
// 否则界面上拨一个开关会顺手把别的开关也改掉。
func TestDefaultPrefsBoolPointersAreDistinct(t *testing.T) {
	def := DefaultPrefs()
	if def.Preview == nil || def.PayloadPreview == nil || def.CommandMenu == nil || def.ChromeHide == nil ||
		def.PayloadViz == nil || def.BarLeftHidden == nil || def.UpdateAutoCheck == nil || def.UpdateAutoRebase == nil ||
		def.LiquidGlass == nil {
		t.Fatal("默认值里有 nil 的布尔指针")
	}
	if *def.LiquidGlass {
		t.Fatal("液态玻璃默认应关闭")
	}
	*def.PayloadPreview = false
	if !*def.Preview {
		t.Fatal("payload_preview 与 preview 共用了同一个指针")
	}
	*def.PayloadPreview = true
	*def.Preview = false
	if !*def.ChromeHide {
		t.Fatal("preview 与 chrome_hide 共用了同一个指针")
	}
	*def.CommandMenu = true
	if *def.PayloadViz || *def.BarLeftHidden {
		t.Fatal("command_menu 与 payload_viz / bar_left_hidden 共用了同一个指针")
	}
	if *def.UpdateAutoRebase {
		t.Fatal("自动变基默认应关闭")
	}
	*def.UpdateAutoRebase = true
	if !*def.UpdateAutoCheck {
		t.Fatal("自动变基与自动检查共用了同一个指针")
	}
}
func TestDefaultPrefsThemeStyleIsMiuixAndKeepsExplicitMD3(t *testing.T) {
	if got := DefaultPrefs().ThemeStyle; got != "miuix" {
		t.Fatalf("DefaultPrefs().ThemeStyle = %q, want miuix", got)
	}

	legacy := Prefs{}
	if err := legacy.NormalizeThemeStyle(); err != nil || legacy.ThemeStyle != "miuix" {
		t.Fatalf("missing theme_style = %q, err = %v", legacy.ThemeStyle, err)
	}

	explicit := Prefs{ThemeStyle: "md3"}
	if err := explicit.NormalizeThemeStyle(); err != nil || explicit.ThemeStyle != "md3" {
		t.Fatalf("explicit MD3 preference changed: %q, err = %v", explicit.ThemeStyle, err)
	}
}
func TestBrandPrefsDefaultsNormalizeAndLoadLegacyFiles(t *testing.T) {
	defaults := DefaultPrefs()
	if defaults.BrandName != "MicroChat" || defaults.BrandIcon != "spark" || defaults.WelcomeText != "有什么想聊的？" {
		t.Fatalf("unexpected brand defaults: %+v", defaults)
	}

	paths := Paths{DataDir: t.TempDir()}
	paths.ConfigDir = filepath.Join(paths.DataDir, "config")
	if err := SavePrefs(paths, Prefs{BrandName: "  Studio  ", BrandIcon: "bot", WelcomeText: "  你好  "}); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}
	got, err := LoadPrefs(paths)
	if err != nil {
		t.Fatalf("LoadPrefs: %v", err)
	}
	if got.BrandName != "Studio" || got.BrandIcon != "bot" || got.WelcomeText != "你好" {
		t.Fatalf("brand prefs were not normalized: %+v", got)
	}

	if err := SaveJSON(paths.Config("prefs.json"), map[string]string{"theme": "dark"}); err != nil {
		t.Fatalf("write legacy prefs: %v", err)
	}
	got, err = LoadPrefs(paths)
	if err != nil {
		t.Fatalf("LoadPrefs legacy: %v", err)
	}
	if got.BrandName != defaults.BrandName || got.BrandIcon != defaults.BrandIcon || got.WelcomeText != defaults.WelcomeText {
		t.Fatalf("legacy prefs must inherit brand defaults: %+v", got)
	}
}

func TestSavePrefsEmptyBrandTextUsesDefaults(t *testing.T) {
	paths := Paths{DataDir: t.TempDir()}
	paths.ConfigDir = filepath.Join(paths.DataDir, "config")
	if err := SavePrefs(paths, Prefs{BrandName: " \t", BrandIcon: "chat", WelcomeText: "\n"}); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}
	got, err := LoadPrefs(paths)
	if err != nil {
		t.Fatalf("LoadPrefs: %v", err)
	}
	if got.BrandName != "MicroChat" || got.BrandIcon != "chat" || got.WelcomeText != "有什么想聊的？" {
		t.Fatalf("empty brand text must restore defaults: %+v", got)
	}
}

func TestFeaturePrefsMissingFileDefaultsToAllEnabled(t *testing.T) {
	if len(DefaultPrefs().Features.Disabled) != 0 {
		t.Fatalf("默认功能应全开：%v", DefaultPrefs().Features.Disabled)
	}
	paths := Paths{DataDir: t.TempDir()}
	paths.ConfigDir = filepath.Join(paths.DataDir, "config")
	got, err := LoadPrefs(paths)
	if err != nil {
		t.Fatalf("LoadPrefs: %v", err)
	}
	if len(got.Features.Disabled) != 0 {
		t.Fatalf("缺文件时功能应全开，得到 %v", got.Features.Disabled)
	}
	if !slices.Equal(FeatureIDs, []string{"chat", "image", "project", "claw"}) {
		t.Fatalf("功能清单顺序不对：%v", FeatureIDs)
	}
}

func TestFeaturePrefsNormalizeAndRoundTrip(t *testing.T) {
	normalized := FeaturePrefs{Disabled: []string{"claw", "image", "claw"}}.Normalize()
	if !slices.Equal(normalized.Disabled, []string{"image", "claw"}) {
		t.Fatalf("Normalize 应按固定顺序排并去重，得到 %v", normalized.Disabled)
	}

	paths := Paths{DataDir: t.TempDir()}
	paths.ConfigDir = filepath.Join(paths.DataDir, "config")
	if err := SavePrefs(paths, Prefs{Features: FeaturePrefs{Disabled: []string{"claw", "project"}}}); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}

	raw, err := os.ReadFile(paths.Config("prefs.json"))
	if err != nil {
		t.Fatalf("读 prefs.json：%v", err)
	}
	var onDisk Prefs
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("解析 prefs.json：%v", err)
	}
	if !slices.Equal(onDisk.Features.Disabled, []string{"project", "claw"}) {
		t.Fatalf("落盘应按固定顺序规范化，得到 %v", onDisk.Features.Disabled)
	}

	got, err := LoadPrefs(paths)
	if err != nil {
		t.Fatalf("LoadPrefs: %v", err)
	}
	if !slices.Equal(got.Features.Disabled, []string{"project", "claw"}) {
		t.Fatalf("Save/Load 未保留功能关闭列表：%v", got.Features.Disabled)
	}
}

func TestFeaturePrefsValidateRejectsInvalid(t *testing.T) {
	cases := []struct {
		name     string
		disabled []string
		wantMsg  string
	}{
		{"unknown id", []string{"project", "music"}, "music"},
		{"duplicate id", []string{"claw", "claw"}, "claw"},
		{"all disabled", []string{"chat", "image", "project", "claw"}, "至少要保留一个功能"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := FeaturePrefs{Disabled: tc.disabled}.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("Validate 应报错且点名 %q，得到 %v", tc.wantMsg, err)
			}
		})
	}

	paths := Paths{DataDir: t.TempDir()}
	paths.ConfigDir = filepath.Join(paths.DataDir, "config")
	if err := SavePrefs(paths, Prefs{Features: FeaturePrefs{Disabled: []string{"music"}}}); err == nil {
		t.Fatal("SavePrefs 应拒绝未知功能")
	}
	if _, err := os.Stat(paths.Config("prefs.json")); !os.IsNotExist(err) {
		t.Fatal("校验失败时不应写出 prefs.json")
	}
}
