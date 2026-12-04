package main

import (
	"reflect"
	"testing"
)

func TestParseCORSAllowedOrigins(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    []string
		wantErr bool
	}{
		{
			name:  "defaults for local development",
			value: "",
			want:  []string{"http://localhost:5173", "http://wails.localhost:*", "http://localhost:*"},
		},
		{
			name:  "trims configured origins",
			value: " https://site.example, https://desktop.example ",
			want:  []string{"https://site.example", "https://desktop.example"},
		},
		{
			name:    "rejects empty entries",
			value:   "https://site.example,,https://desktop.example",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCORSAllowedOrigins(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseCORSAllowedOrigins() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseCORSAllowedOrigins() = %v, want %v", got, tt.want)
			}
		})
	}
}
