package platform

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestTaskDefinition(t *testing.T) {
	const owner = "S-1-5-21-42"
	const binary = `C:\Users\田中 & Co\.lacia\bin\lacia.exe`
	const tools = `C:\Users\田中 & Co\.lacia`
	const config = `C:\Users\田中 & Co\.lacia\config\lacia.conf`
	const state = `C:\Users\田中 & Co\.lacia\state\`
	const root = `C:\Users\田中 & Co\lacia`
	def := ServiceDef{
		Label:  "jp.imoz.lacia.serve",
		Binary: binary,
		Args:   []string{"serve", "--windows-task-home", tools, "--config", config, "--state", state},
		Dir:    root,
	}
	definition, err := taskXML(owner, def)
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
	// A backslash before the closing quotation mark is doubled, so that
	// the quotation mark ends the argument.
	if task.Exe != binary || task.Args != `serve --windows-task-home "`+tools+`" --config "`+config+`" --state "`+state+`\"` || task.Dir != root {
		t.Fatalf("the task does not preserve literal paths: %+v", task)
	}
	if task.Multiple != "IgnoreNew" || task.Limit != "PT0S" {
		t.Fatalf("unexpected task settings: %+v", task)
	}
	def.Dir = strings.ReplaceAll(root, "田中", "%USERNAME%")
	if _, err := taskXML(owner, def); err == nil {
		t.Fatal("a path with an environment placeholder must not be expanded by the scheduler")
	}
}
