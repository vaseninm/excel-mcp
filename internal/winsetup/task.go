package winsetup

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"strings"
	"unicode/utf16"
)

// commandLine quotes arguments the way Windows programs take them apart again.
func commandLine(arguments []string) string {
	var line strings.Builder
	for index, argument := range arguments {
		if index > 0 {
			line.WriteByte(' ')
		}
		if argument != "" && !strings.ContainsAny(argument, " \t\"") {
			line.WriteString(argument)
			continue
		}
		line.WriteByte('"')
		slashes := 0
		for _, character := range argument {
			switch character {
			case '\\':
				slashes++
				continue
			case '"':
				line.WriteString(strings.Repeat(`\`, 2*slashes+1))
			default:
				line.WriteString(strings.Repeat(`\`, slashes))
			}
			slashes = 0
			line.WriteRune(character)
		}
		line.WriteString(strings.Repeat(`\`, 2*slashes))
		line.WriteByte('"')
	}
	return line.String()
}

// taskXML starts the program at this user's sign-in with ordinary rights and
// lets it run without a time limit, on battery too. The mark in the description
// identifies the definition: the task list prints other text in a code page
// that can lose the letters of a user name.
func taskXML(userSID string, program Program) (definition []byte, mark string) {
	escape := func(text string) string {
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(text))
		return escaped.String()
	}
	body := fmt.Sprintf(`<Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%[1]s</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>%[1]s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
    <RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure>
  </Settings>
  <Actions Context="Author"><Exec><Command>%[2]s</Command><Arguments>%[3]s</Arguments></Exec></Actions>`,
		escape(userSID), escape(program.Executable), escape(commandLine(program.Arguments)))
	sum := sha256.Sum256([]byte(body))
	mark = "definition:" + hex.EncodeToString(sum[:])
	text := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Excel MCP connects assistants to open workbooks. %s</Description></RegistrationInfo>
  %s
</Task>
`, mark, body)
	encoded := binary.LittleEndian.AppendUint16(nil, 0xfeff)
	for _, unit := range utf16.Encode([]rune(strings.ReplaceAll(text, "\n", "\r\n"))) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	return encoded, mark
}

// sameTask reads what the task list prints, in whatever encoding.
func sameTask(printed []byte, mark string) bool {
	text := string(bytes.ReplaceAll(printed, []byte{0}, nil))
	return strings.Contains(text, mark) && !strings.Contains(text, "<Enabled>false</Enabled>")
}
