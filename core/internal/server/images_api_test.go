package server

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"testing"
	"time"

	"microchat/internal/imagegen"
	"microchat/internal/model"
)

func TestImageGenerationCancelAndArchive(t *testing.T) {
	var pngFile bytes.Buffer
	if err := png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	upstream := newHungUpstream(t, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(pngFile.Bytes())+`"}]}`)
	box := newDummySandbox(t)
	if rec := call(box.server, "POST", "/api/v1/providers",
		`{"id":"images","vendor":"custom","base_url":"`+upstream.server.URL+`/v1"}`); rec.Code != http.StatusCreated {
		t.Fatalf("添加生图渠道：%d %s", rec.Code, rec.Body)
	}

	const path = "/api/v1/images"
	const body = `{"provider":"images","family":"gpt-image","model":"gpt-image-2.6-flare","prompt":"一座蓝色的灯塔","size":"1024x1536","quality":"low"}`
	start := func(body string) imagegen.Job {
		t.Helper()
		rec := call(box.server, "POST", path, body)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("提交生图：%d %s", rec.Code, rec.Body)
		}
		return decodeBody[imagegen.Job](t, rec)
	}
	waitFor := func(id, status string) imagegen.Job {
		t.Helper()
		var page imagegen.Page
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			rec := call(box.server, "GET", path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("读取生图：%d %s", rec.Code, rec.Body)
			}
			page = decodeBody[imagegen.Page](t, rec)
			for _, job := range page.Entries {
				if job.ID == id && job.Status == status {
					return job
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("任务 %s 未进入 %s：%+v", id, status, page)
		return imagegen.Job{}
	}

	first := start(body)
	select {
	case <-upstream.started:
	case <-time.After(3 * time.Second):
		t.Fatal("首个生图请求未到达上游")
	}
	waitFor(first.ID, "running")
	if rec := call(box.server, "POST", path, body); rec.Code != http.StatusConflict {
		t.Fatalf("并发提交应被拒绝：%d %s", rec.Code, rec.Body)
	}
	rec := call(box.server, "POST", "/api/v1/tasks/"+first.TaskID+"/cancel", "")
	if rec.Code != http.StatusOK || !decodeBody[map[string]bool](t, rec)["canceled"] {
		t.Fatalf("取消生图：%d %s", rec.Code, rec.Body)
	}
	waitFor(first.ID, "canceled")
	if rec := call(box.server, "GET", path+"/"+first.ID+"/file", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("已取消的任务有可下载结果：%d", rec.Code)
	}

	second := start(body)
	job := waitFor(second.ID, "done")
	if job.Prompt != "一座蓝色的灯塔" || job.Size != "1024x1536" || job.Quality != "low" || job.Model != "gpt-image-2.6-flare" {
		t.Fatalf("归档参数变化：%+v", job)
	}
	saved := path + "/" + second.ID
	file := call(box.server, "GET", saved+"/file?download=1", "")
	if file.Code != http.StatusOK || file.Header().Get("Content-Type") != "image/png" ||
		file.Header().Get("Content-Disposition") != "attachment; filename="+second.ID+".png" ||
		!bytes.Equal(file.Body.Bytes(), pngFile.Bytes()) {
		t.Fatalf("下载未返回原始 PNG：%d %v", file.Code, file.Header())
	}
	if invalid := call(box.server, "POST", path, `{"provider":"images","family":"grok-image","model":"grok-imagine-image-2.0","prompt":"灯塔","quality":"high"}`); invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("Grok 不支持高画质档：%d %s", invalid.Code, invalid.Body)
	}
	grok := start(`{"provider":"images","family":"grok-image","model":"grok-imagine-image-2.0","prompt":"灯塔","aspect_ratio":"16:9","resolution":"2k","quality":"medium","source_image_id":"` + second.ID + `"}`)
	grok = waitFor(grok.ID, "done")
	if grok.GroupID != second.ID || grok.Family != model.ImageFamilyGrok || grok.AspectRatio != "16:9" || grok.Resolution != "2k" || grok.Quality != "medium" || grok.Size != "" {
		t.Fatalf("Grok 归档参数变化：%+v", grok)
	}
	groupPath := path + "?group_id=" + second.ID
	variants := decodeBody[imagegen.Page](t, call(box.server, "GET", groupPath, ""))
	if len(variants.Entries) != 2 || variants.Entries[0].ID != grok.ID || variants.Entries[1].ID != second.ID {
		t.Fatalf("原图与备选未按组返回：%+v", variants.Entries)
	}
	if rec := call(box.server, "DELETE", saved, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("删除生成图像：%d %s", rec.Code, rec.Body)
	}
	variants = decodeBody[imagegen.Page](t, call(box.server, "GET", groupPath, ""))
	if len(variants.Entries) != 1 || variants.Entries[0].ID != grok.ID {
		t.Fatalf("删除首图后备选归属变化：%+v", variants.Entries)
	}
	if rec := call(box.server, "DELETE", path+"/"+grok.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("删除 Grok 图片：%d %s", rec.Code, rec.Body)
	}
	page := decodeBody[imagegen.Page](t, call(box.server, "GET", path, ""))
	if len(page.Entries) != 0 {
		t.Fatalf("删除后历史仍有记录：%+v", page.Entries)
	}
}
