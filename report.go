package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/xuri/excelize/v2"
)

// WriteReport 生成 Excel 报告：汇总页 + 明细页（重复行高亮）+ 待修复日期页。
func WriteReport(results []MoveResult, dupGroups [][]PhotoItem, scannedTotal int, outPath string) error {
	f := excelize.NewFile()
	defer f.Close()

	// 样式：表头蓝底白字；重复行/待修复行高亮
	headerStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"4472C4"}},
	})
	if err != nil {
		return err
	}
	dupStyle, err := f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FCE4EC"}},
	})
	if err != nil {
		return err
	}
	noDateStyle, err := f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFF3CD"}},
	})
	if err != nil {
		return err
	}

	// ---- 汇总页 ----
	const summary = "整理汇总"
	f.SetSheetName(f.GetSheetName(0), summary)
	set := func(cell, val string) {
		_ = f.SetCellValue(summary, cell, val)
	}
	set("A1", "照片整理报告")
	set("A2", fmt.Sprintf("生成时间：%s", time.Now().Format("2006-01-02 15:04:05")))

	moved := len(results)
	dupMoved := 0
	noDateCount := 0
	yearMonth := map[string]int{}
	sourceCount := map[string]int{}
	for _, r := range results {
		if r.Item.IsDuplicate {
			dupMoved++
		}
		if r.Item.IsNoDate() {
			noDateCount++
		}
		if !r.Item.IsDuplicate && !r.Item.IsNoDate() {
			yearMonth[r.Item.ResolvedDate.Format("2006-01")]++
		}
		sourceCount[r.Item.DateSource]++
	}
	rows := [][2]string{
		{"扫描照片总数", fmt.Sprintf("%d", scannedTotal)},
		{"本次整理数量", fmt.Sprintf("%d", moved)},
		{"重复照片组数", fmt.Sprintf("%d", len(dupGroups))},
		{"移入“重复照片”文件夹", fmt.Sprintf("%d", dupMoved)},
		{"无有效日期（待修复）", fmt.Sprintf("%d", noDateCount)},
	}
	addRows := func(startRow int, rows [][2]string) int {
		r := startRow
		for _, row := range rows {
			set(fmt.Sprintf("A%d", r), row[0])
			set(fmt.Sprintf("B%d", r), row[1])
			r++
		}
		return r
	}
	r := addRows(4, rows)
	set(fmt.Sprintf("A%d", r+1), "按年月归档统计")
	r += 2
	keys := make([]string, 0, len(yearMonth))
	for k := range yearMonth {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		set(fmt.Sprintf("A%d", r), k)
		set(fmt.Sprintf("B%d", r), fmt.Sprintf("%d", yearMonth[k]))
		r++
	}
	r += 2
	set(fmt.Sprintf("A%d", r), "日期来源统计（用于定位需修复的元数据）")
	r++
	for _, src := range []string{"EXIF", "创建时间", "修改时间", "文件名", "无"} {
		if sourceCount[src] > 0 {
			set(fmt.Sprintf("A%d", r), src)
			set(fmt.Sprintf("B%d", r), fmt.Sprintf("%d", sourceCount[src]))
			r++
		}
	}
	_ = f.SetColWidth(summary, "A", "A", 28)
	_ = f.SetColWidth(summary, "B", "B", 14)

	// ---- 明细页 ----
	const detail = "文件明细"
	if _, err := f.NewSheet(detail); err != nil {
		return err
	}
	headers := []string{"序号", "文件名", "原路径", "新路径", "大小(字节)", "归档日期", "日期来源", "是否重复"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue(detail, cell, h)
		_ = f.SetCellStyle(detail, cell, cell, headerStyle)
	}
	for i, res := range results {
		row := i + 2
		isDup := res.Item.IsDuplicate
		isNoDate := res.Item.IsNoDate()
		dateText := ""
		if !isNoDate {
			dateText = res.Item.ResolvedDate.Format("2006-01-02 15:04")
		}
		vals := []string{
			fmt.Sprintf("%d", i+1),
			filepath.Base(res.Item.Path),
			res.Item.Path,
			res.Target,
			fmt.Sprintf("%d", res.Item.Size),
			dateText,
			res.Item.DateSource,
			map[bool]string{true: "是", false: "否"}[isDup],
		}
		for c, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(c+1, row)
			_ = f.SetCellValue(detail, cell, v)
			if isDup {
				_ = f.SetCellStyle(detail, cell, cell, dupStyle)
			} else if isNoDate {
				_ = f.SetCellStyle(detail, cell, cell, noDateStyle)
			}
		}
	}
	_ = f.SetColWidth(detail, "A", "B", 6)
	_ = f.SetColWidth(detail, "C", "D", 60)
	_ = f.SetColWidth(detail, "E", "F", 12)
	_ = f.SetColWidth(detail, "G", "H", 10)

	// ---- 待修复日期页 ----
	const noDate = "待修复日期"
	noDateItems := []MoveResult{}
	for _, r := range results {
		if r.Item.IsNoDate() && !r.Item.IsDuplicate {
			noDateItems = append(noDateItems, r)
		}
	}
	if len(noDateItems) > 0 {
		if _, err := f.NewSheet(noDate); err != nil {
			return err
		}
		note := "以下照片未找到任何有效日期（EXIF/创建/修改/文件名均不可用），已移入“待修复日期”文件夹。请补全日期属性后重新整理。"
		_ = f.SetCellValue(noDate, "A1", note)
		nh := []string{"文件名", "原路径", "大小(字节)"}
		for i, h := range nh {
			cell, _ := excelize.CoordinatesToCellName(i+1, 3)
			_ = f.SetCellValue(noDate, cell, h)
			_ = f.SetCellStyle(noDate, cell, cell, headerStyle)
		}
		for i, r := range noDateItems {
			row := i + 4
			vals := []string{
				filepath.Base(r.Item.Path),
				r.Item.Path,
				fmt.Sprintf("%d", r.Item.Size),
			}
			for c, v := range vals {
				cell, _ := excelize.CoordinatesToCellName(c+1, row)
				_ = f.SetCellValue(noDate, cell, v)
			}
		}
		_ = f.SetColWidth(noDate, "A", "B", 30)
		_ = f.SetColWidth(noDate, "C", "C", 12)
	}

	return f.SaveAs(outPath)
}
