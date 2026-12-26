package main

import (
	"reflect"
	"testing"
)

func TestWithoutEnvironment(t *testing.T) {
	env := []string{"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-1", "HOME=/tmp/test", "EMPTY="}
	got := withoutEnvironment(env, "DISPLAY", "WAYLAND_DISPLAY")
	want := []string{"HOME=/tmp/test", "EMPTY="}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("withoutEnvironment() = %#v, want %#v", got, want)
	}
}

func TestEnvironmentWithPreservesExplicitEmptyValue(t *testing.T) {
	got := environmentWith([]string{"TS3_TEST_IDENTITY=old", "PATH=/bin"}, "TS3_TEST_IDENTITY=")
	want := []string{"PATH=/bin", "TS3_TEST_IDENTITY="}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("environmentWith() = %#v, want %#v", got, want)
	}
}
