package platform

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
)

const taskDescription = "Lacia: start the local server at sign-in"

// plainArgument is an argument the scheduler passes on without quotes.
var plainArgument = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// taskXML is the definition Task Scheduler reads. It is built on every OS,
// so that any CI can compare it.
func taskXML(sid string, def ServiceDef) (string, error) {
	// The scheduler may expand environment placeholders in the executable,
	// arguments and working directory. These must be literal paths.
	for _, value := range append([]string{def.Binary, def.Dir}, def.Args...) {
		if strings.ContainsAny(value, "\"%\r\n\x00") {
			return "", fmt.Errorf("Windowsタスクのパスとして使えない文字が含まれています: %s", value)
		}
	}
	args := make([]string, len(def.Args))
	for i, arg := range def.Args {
		args[i] = arg
		if !plainArgument.MatchString(arg) {
			args[i] = taskArgument(arg)
		}
	}
	escape := func(value string) string {
		var escaped strings.Builder
		xml.EscapeText(&escaped, []byte(value))
		return escaped.String()
	}
	return fmt.Sprintf(`<Task version="1.3" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>%s</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="owner"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure>
  </Settings>
  <Actions Context="owner"><Exec><Command>%s</Command><Arguments>%s</Arguments><WorkingDirectory>%s</WorkingDirectory></Exec></Actions>
</Task>`, escape(taskDescription), escape(sid), escape(sid), escape(def.Binary), escape(strings.Join(args, " ")), escape(def.Dir)), nil
}

// The paths have already been checked for quotation marks. Only backslashes
// immediately before the closing quotation mark need doubling.
func taskArgument(path string) string {
	return `"` + path + strings.Repeat(`\`, len(path)-len(strings.TrimRight(path, `\`))) + `"`
}
