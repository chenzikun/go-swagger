package main

import (
	"fmt"
	"io"
)

// report 收集检查结果并输出汇总。
type report struct {
	w      io.Writer
	passed int
	failed []string
	bugs   []string
	fixed  []string
}

func (r *report) section(title string) {
	fmt.Fprintf(r.w, "\n%s\n", title)
}

// check 断言一项应当可用的能力，失败即视为回归。
func (r *report) check(name string, fn func() error) {
	if err := fn(); err != nil {
		r.failed = append(r.failed, fmt.Sprintf("%s: %v", name, err))
		fmt.Fprintf(r.w, "  [FAIL] %s\n         %v\n", name, err)
		return
	}
	r.passed++
	fmt.Fprintf(r.w, "  [PASS] %s\n", name)
}

// known 断言一项已知存在缺陷的能力。复现缺陷记为 BUG；若意外通过说明缺陷已修复。
func (r *report) known(name, issue string, fn func() error) {
	err := fn()
	if err == nil {
		r.fixed = append(r.fixed, name)
		fmt.Fprintf(r.w, "  [FIXED] %s\n          缺陷已修复，请把该项改为 check\n", name)
		return
	}
	r.bugs = append(r.bugs, fmt.Sprintf("%s\n         现象: %v\n         原因: %s", name, err, issue))
	fmt.Fprintf(r.w, "  [BUG]  %s\n         现象: %v\n         原因: %s\n", name, err, issue)
}

// summarize 打印汇总并返回是否没有回归。
func (r *report) summarize() bool {
	fmt.Fprintf(r.w, "\n%s\n", "==== 汇总 ====")
	fmt.Fprintf(r.w, "通过 %d 项，回归 %d 项，已确认缺陷 %d 项，缺陷已修复 %d 项\n",
		r.passed, len(r.failed), len(r.bugs), len(r.fixed))

	if len(r.failed) > 0 {
		fmt.Fprintln(r.w, "\n回归（需要修复）:")
		for _, item := range r.failed {
			fmt.Fprintf(r.w, "  - %s\n", item)
		}
	}
	if len(r.bugs) > 0 {
		fmt.Fprintln(r.w, "\n已确认缺陷（不计入失败）:")
		for _, item := range r.bugs {
			fmt.Fprintf(r.w, "  - %s\n", item)
		}
	}
	if len(r.fixed) > 0 {
		fmt.Fprintln(r.w, "\n缺陷已修复，请把对应检查从 known 改为 check:")
		for _, item := range r.fixed {
			fmt.Fprintf(r.w, "  - %s\n", item)
		}
	}
	return len(r.failed) == 0
}
