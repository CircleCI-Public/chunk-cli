package ui

import (
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestConfirm(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		defaultYes bool
		want       bool
	}{
		{
			name:       "y says yes when yes is the default",
			key:        "y",
			defaultYes: true,
			want:       true,
		},
		{
			name: "y says yes when no is the default",
			key:  "y",
			want: true,
		},
		{
			name:       "enter takes a default yes",
			key:        "enter",
			defaultYes: true,
			want:       true,
		},
		{
			name: "enter takes a default no",
			key:  "enter",
		},
		{
			name:       "n says no",
			key:        "n",
			defaultYes: true,
		},
		{
			name:       "esc says no",
			key:        "esc",
			defaultYes: true,
		},
		{
			name:       "q says no",
			key:        "q",
			defaultYes: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Check(t, cmp.Equal(ConfirmYes(tt.key, tt.defaultYes), tt.want))
		})
	}
	assert.Check(t, cmp.Equal(ConfirmHint(true), "[y]/n"))
	assert.Check(t, cmp.Equal(ConfirmHint(false), "y/[n]"))
}
