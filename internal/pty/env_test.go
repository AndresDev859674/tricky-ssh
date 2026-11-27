package pty

import (
	"reflect"
	"testing"
)

func TestResolveCommandIncludesSecurityOptions(t *testing.T) {
	target := &SSHTarget{
		Host:        "localhost",
		Port:        22,
		User:        "tricky",
		BlockMining: true,
		Options: []string{
			"PasswordAuthentication=no",
			"KbdInteractiveAuthentication=no",
			"ClearAllForwardAddresses=yes",
			"ForwardAgent=no",
			"ForwardX11=no",
			"ExitOnForwardFailure=yes",
			"PermitLocalCommand=no",
		},
	}
	got, err := resolveCommand(target)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ssh", "-tt", "-o", "ServerAliveInterval=30", "-p", "22",
		"-o", "PasswordAuthentication=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "ClearAllForwardAddresses=yes",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "PermitLocalCommand=no",
		"tricky@localhost",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolveCommand() = %q; want %q", got, want)
	}
}
