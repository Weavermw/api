package auth

import "testing"

func TestValidateJWTSecret(t *testing.T) {
	tests := []struct {
		name    string
		secret  string
		wantErr bool
	}{
		{name: "missing", secret: "", wantErr: true},
		{name: "whitespace", secret: "                                ", wantErr: true},
		{name: "short", secret: "a-very-short-secret", wantErr: true},
		{name: "minimum length", secret: "0123456789abcdef0123456789abcdef"},
		{name: "surrounding whitespace", secret: "  0123456789abcdef0123456789abcdef  "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateJWTSecret(tt.secret)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateJWTSecret() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
