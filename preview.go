package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// 压缩模式的灯箱清单。
//
// 压缩模式现在和整理模式共用同一张灯箱：左边调参数，右边就是“本次会处理的图片”。
// 清单走的是真正开跑用的同一份筛选规则（buildPlan），所以灯箱里看到的，
// 就是会被处理的那批；卡片上的日期、大小、实况标记也和整理模式同一套字段。

// previewItemsLimit 是灯箱清单的上限。灯箱按页取图，几千张也翻不完；
// 卡在上限是为了不让一次点击扫几十万文件、卡住界面。
const previewItemsLimit = 400

type previewItem struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // image / raw
	Size       int64  `json:"size"`
	SizeText   string `json:"sizeText"`
	Date       string `json:"date"`
	DateSource string `json:"dateSource"`
	Live       string `json:"live"`
}

type previewListResult struct {
	Items []previewItem `json:"items"`
	// Total 是本次会处理的图片总数（不含视频）。
	Total int `json:"total"`
	// Videos 是本次会处理、但灯箱画不出来的视频数量。
	Videos int `json:"videos"`
	// Truncated 表示清单被 previewItemsLimit 截断。
	Truncated bool   `json:"truncated"`
	Error     string `json:"error,omitempty"`
}

// previewCompressSources 返回本次压缩会处理的图片（不含视频：视频不解码成图）。
// 只读：不建目录、不写文件，随时可以调用。
func previewCompressSources(cfgJSON string) string {
	var wire configWire
	if err := json.Unmarshal([]byte(cfgJSON), &wire); err != nil {
		return previewErrorJSON("配置解析失败: " + err.Error())
	}
	c := wire.Config
	// 清单只关心“扫出哪些图片”，输出目录参不参与无关紧要。
	// 没填输出目录时临时按「输出到源」算，免得因为缺目录而直接失败。
	if c.DstPath == "" {
		c.OutputToSource = true
	}
	if err := c.validate(); err != nil {
		return previewErrorJSON(err.Error())
	}
	plan, err := c.buildPlan()
	if err != nil {
		return previewErrorJSON(err.Error())
	}

	res := previewListResult{Items: make([]previewItem, 0, 64)}
	for _, it := range plan.items {
		kind := c.kindOfPath(it.src)
		if kind != kindImage && kind != kindRaw {
			if kind == kindVideo {
				res.Videos++
			}
			continue
		}
		res.Total++
		if len(res.Items) >= previewItemsLimit {
			res.Truncated = true
			continue
		}
		kindName := "image"
		if kind == kindRaw {
			kindName = "raw"
		}
		item := previewItem{
			Path: it.src,
			Name: filepath.Base(it.src),
			Kind: kindName,
			Live: findLiveCompanion(it.src),
		}
		// 日期与大小沿用整理模式那套解析：卡片上两边的信息口径必须一致。
		fi := it.fi
		if fi == nil {
			if st, err := os.Stat(it.src); err == nil {
				fi = st
			}
		}
		if fi != nil {
			p := buildItem(it.src, fi)
			item.Size = p.Size
			item.SizeText = p.SizeText()
			if !p.IsNoDate() {
				item.Date = p.ResolvedDate.Format("2006-01-02")
			}
			item.DateSource = p.DateSource
		}
		res.Items = append(res.Items, item)
	}
	if res.Total == 0 {
		if res.Videos > 0 {
			return previewErrorJSON("本次只会处理视频，灯箱里没有图片可看")
		}
		return previewErrorJSON("当前筛选条件下没有可预览的图片")
	}
	b, err := json.Marshal(res)
	if err != nil {
		return previewErrorJSON("预览清单生成失败: " + err.Error())
	}
	return string(b)
}

func previewErrorJSON(msg string) string {
	b, _ := json.Marshal(previewListResult{Error: msg})
	return string(b)
}
