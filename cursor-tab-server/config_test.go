package main

import (
	"os"
	"testing"
)

func TestExampleHasNoCredentials(t *testing.T) {
	contents, err := os.ReadFile("config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseTokenYAML(contents); err == nil {
		t.Fatal("空白配置不应允许启动")
	}
}
