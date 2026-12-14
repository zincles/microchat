package server

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	"microchat/internal/config"
)

const tinyPNGDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

type agentAvatarBody struct {
	ID     string `json:"id"`
	Avatar *struct {
		Kind    string `json:"kind"`
		Emoji   string `json:"emoji"`
		ImageID string `json:"image_id"`
	} `json:"avatar"`
}

func createAvatarAgent(t *testing.T, box *dummySandbox) agentAvatarBody {
	t.Helper()
	rec := call(box.server, "POST", "/api/v1/agents", fmt.Sprintf(`{"name":"头像测试","avatar":{"kind":"image","image_data":%q}}`, tinyPNGDataURL))
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建头像智能体 = %d（%s）", rec.Code, rec.Body.String())
	}
	return decodeBody[agentAvatarBody](t, rec)
}

func TestAgentAvatarImageRoundTrip(t *testing.T) {
	box := newDummySandbox(t)
	created := createAvatarAgent(t, box)
	if created.Avatar == nil || created.Avatar.Kind != "image" || created.Avatar.ImageID == "" {
		t.Fatalf("创建回执没有图片头像：%+v", created)
	}
	path := config.AgentAvatarPath(box.server.paths, created.Avatar.ImageID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("头像文件没落盘：%v", err)
	}
	rec := call(box.server, "GET", "/api/v1/agent-avatars/"+created.Avatar.ImageID, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("读头像 = %d（%s）", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Body.Len() == 0 {
		t.Fatal("头像响应为空")
	}

	rec = call(box.server, "PATCH", "/api/v1/agents/"+created.ID, `{"avatar":{"kind":"emoji","emoji":"🧮"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("换 emoji 头像 = %d（%s）", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("旧头像文件应该被清理，stat 错误为 %v", err)
	}
	if rec := call(box.server, "GET", "/api/v1/agent-avatars/"+created.Avatar.ImageID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("旧头像还能读 = %d", rec.Code)
	}

	rec = call(box.server, "PATCH", "/api/v1/agents/"+created.ID, `{"avatar":{}}`)
	if rec.Code != http.StatusOK || decodeBody[agentAvatarBody](t, rec).Avatar != nil {
		t.Fatalf("清除头像失败 = %d（%s）", rec.Code, rec.Body.String())
	}
}

func TestAgentAvatarCopyKeepsSharedFileUntilLastDelete(t *testing.T) {
	box := newDummySandbox(t)
	created := createAvatarAgent(t, box)
	if created.Avatar == nil || created.Avatar.ImageID == "" {
		t.Fatalf("创建回执没有图片头像：%+v", created)
	}
	path := config.AgentAvatarPath(box.server.paths, created.Avatar.ImageID)

	copied := decodeBody[agentAvatarBody](t, call(box.server, "POST", "/api/v1/agents/"+created.ID+"/copy", ""))
	if copied.Avatar == nil || copied.Avatar.ImageID != created.Avatar.ImageID {
		t.Fatalf("副本没有共用头像：%+v", copied)
	}
	if rec := call(box.server, "DELETE", "/api/v1/agents/"+created.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("删除原件 = %d（%s）", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("副本还引用头像时文件不该删：%v", err)
	}
	if rec := call(box.server, "DELETE", "/api/v1/agents/"+copied.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("删除副本 = %d（%s）", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("最后一个引用删掉后头像应清理，stat 错误为 %v", err)
	}
}

func TestAgentAvatarRejectsInvalidInput(t *testing.T) {
	box := newDummySandbox(t)
	for _, body := range []string{
		`{"name":"坏头像","avatar":{"kind":"emoji","emoji":"ab"}}`,
		`{"name":"坏头像","avatar":{"kind":"image","image_data":"data:image/png;base64,not-base64"}}`,
		`{"name":"坏头像","avatar":{"kind":"image"}}`,
	} {
		if rec := call(box.server, "POST", "/api/v1/agents", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("坏头像应 400：body=%s code=%d（%s）", body, rec.Code, rec.Body.String())
		}
	}
}
