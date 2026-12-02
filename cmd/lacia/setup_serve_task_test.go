package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWindowsServeTaskDefinition(t *testing.T) {
	const owner = "S-1-5-21-42"
	const binary = `C:\Users\田中 & Co\.lacia\bin\lacia.exe`
	const tools = `C:\Users\田中 & Co\.lacia`
	const config = `C:\Users\田中 & Co\.lacia\config\lacia.conf`
	const state = `C:\Users\田中 & Co\.lacia\state`
	const root = `C:\Users\田中 & Co\lacia`
	definition, err := windowsServeTaskXML(owner, binary, tools, config, state, root)
	if err != nil {
		t.Fatal(err)
	}
	var task struct {
		XMLName  xml.Name
		Trigger  string `xml:"Triggers>LogonTrigger>UserId"`
		Owner    string `xml:"Principals>Principal>UserId"`
		Logon    string `xml:"Principals>Principal>LogonType"`
		RunLevel string `xml:"Principals>Principal>RunLevel"`
		Exe      string `xml:"Actions>Exec>Command"`
		Args     string `xml:"Actions>Exec>Arguments"`
		Dir      string `xml:"Actions>Exec>WorkingDirectory"`
		Multiple string `xml:"Settings>MultipleInstancesPolicy"`
		Limit    string `xml:"Settings>ExecutionTimeLimit"`
	}
	if err := xml.Unmarshal([]byte(definition), &task); err != nil {
		t.Fatal(err)
	}
	if task.XMLName.Local != "Task" || task.XMLName.Space != "http://schemas.microsoft.com/windows/2004/02/mit/task" ||
		task.Trigger != owner || task.Owner != owner || task.Logon != "InteractiveToken" || task.RunLevel != "LeastPrivilege" {
		t.Fatalf("unexpected task owner or trigger: %+v", task)
	}
	if task.Exe != binary || task.Args != `serve --windows-task-home "`+tools+`" --config "`+config+`" --state "`+state+`"` || task.Dir != root {
		t.Fatalf("the task does not preserve literal paths: %+v", task)
	}
	if task.Multiple != "IgnoreNew" || task.Limit != "PT0S" {
		t.Fatalf("unexpected task settings: %+v", task)
	}
	if _, err := windowsServeTaskXML(owner, binary, tools, config, state, strings.ReplaceAll(root, "田中", "%USERNAME%")); err == nil {
		t.Fatal("a path with an environment placeholder must not be expanded by the scheduler")
	}
}

func TestWindowsTaskRestoresToolsDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old-path")
	t.Setenv("LACIA_HOME", filepath.Join(dir, "old"))
	t.Setenv("PATH", path)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(dir, "task home")
	wantArgs := []string{"--config", filepath.Join(tools, "lacia.conf")}
	gotArgs, err := prepareWindowsServe(append([]string{"--windows-task-home", tools}, wantArgs...))
	if err != nil || !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("serve args = %v, %v; want %v", gotArgs, err, wantArgs)
	}
	if os.Getenv("LACIA_HOME") != tools || os.Getenv("PATH") != filepath.Dir(bin)+string(os.PathListSeparator)+path {
		t.Fatal("scheduled server did not restore the tools directory and keep the launch PATH")
	}
}
