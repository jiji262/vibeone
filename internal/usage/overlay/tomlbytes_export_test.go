package overlay

import (
	"reflect"
	"testing"
)

// 导出门面只包装既有字节工具:结果必须与未导出实现逐项一致,且不改 overlay 自身行为。

func TestValidateCodexTOMLMatchesInternalValidator(t *testing.T) {
	cases := map[string]string{
		"valid":           "model = \"x\"\n\n[mcp_servers.a]\ncommand = \"b\"\n",
		"duplicate_table": "[a]\nx = 1\n[a]\ny = 2\n",
		"bom":             "\ufeffmodel = \"x\"\n",
		"inline_redefine": "[p]\ncustom = { name = \"x\" }\n[p.custom]\nname = \"y\"\n",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			got := ValidateCodexTOML([]byte(input))
			want := validateCodex([]byte(input))
			if (got == nil) != (want == nil) {
				t.Fatalf("ValidateCodexTOML=%v, validateCodex=%v", got, want)
			}
		})
	}
	if ValidateCodexTOML([]byte("[a]\nx = 1\n[a]\n")) == nil {
		t.Fatal("重复表头必须被拒绝")
	}
}

func TestCodexTOMLHeadersLocatesTables(t *testing.T) {
	data := []byte("model = \"x\"\nnote = \"\"\"\n[not.a.header]\n\"\"\"\n\n[model_providers.\"custom\"] # c\nname = \"y\"\n[[tools.list]]\n")
	got := CodexTOMLHeaders(data)
	internal := collectTOMLHeaders(data)
	if len(got) != 2 || len(internal) != 2 {
		t.Fatalf("表头数 = %d/%d, want 2: %+v", len(got), len(internal), got)
	}
	for index, header := range got {
		if header.Start != internal[index].start || header.Array != internal[index].array ||
			!reflect.DeepEqual(header.Parts, internal[index].parts) {
			t.Fatalf("第 %d 个表头与内部实现不一致: %+v vs %+v", index, header, internal[index])
		}
	}
	if !reflect.DeepEqual(got[0].Parts, []string{"model_providers", "custom"}) || got[0].Array {
		t.Fatalf("引号键路径应去引号: %+v", got[0])
	}
	if !got[1].Array || string(data[got[1].Start:got[1].Start+2]) != "[[" {
		t.Fatalf("数组表定位错误: %+v", got[1])
	}
}

func TestCodexTOMLAssignmentsCoversWholeLines(t *testing.T) {
	data := []byte("# top\nmodel = \"x\" # keep\nfeatures.code_mode = true\nlist = [\n  1,\n]\n\n[t]\nk = 1\n")
	headers := CodexTOMLHeaders(data)
	got, err := CodexTOMLAssignments(data, 0, headers[0].Start)
	if err != nil {
		t.Fatal(err)
	}
	internal, _ := scanTOMLAssignments(data, 0, headers[0].Start)
	if len(got) != 3 || len(internal) != 3 {
		t.Fatalf("根赋值数 = %d, want 3: %+v", len(got), got)
	}
	for index, field := range got {
		if field.Start != internal[index].start || field.End != internal[index].end ||
			string(field.Value) != string(internal[index].value) || !reflect.DeepEqual(field.Parts, internal[index].parts) {
			t.Fatalf("第 %d 条赋值与内部实现不一致: %+v", index, field)
		}
	}
	if line := string(data[got[0].Start:got[0].End]); line != "model = \"x\" # keep\n" {
		t.Fatalf("整行应含行尾注释与换行: %q", line)
	}
	if string(got[2].Value) != "[\n  1,\n]" {
		t.Fatalf("多行数组取值 = %q", got[2].Value)
	}
	if _, err := CodexTOMLAssignments([]byte("broken =\n"), 0, len("broken =\n")); err == nil {
		t.Fatal("非法赋值应报错")
	}
}
