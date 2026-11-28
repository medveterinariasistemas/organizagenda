package identity

import (
	"strings"
	"testing"
)

func TestPasswordHashUsesRandomSaltAndBoundedParameters(t *testing.T) {
	password := "a valid long test passphrase"
	first, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || strings.Contains(first, password) {
		t.Fatal("password encoding failed to use independent random salts")
	}
	for _, test := range []struct {
		password string
		valid    bool
	}{{password, true}, {"incorrect passphrase", false}} {
		valid, err := VerifyPassword(first, test.password)
		if err != nil || valid != test.valid {
			t.Fatalf("verification=%v error=%v", valid, err)
		}
	}
	if _, err := VerifyPassword(strings.Replace(first, "m=65536", "m=999999999", 1), password); err == nil {
		t.Fatal("accepted unbounded password parameters")
	}
	for _, password := range []string{"short", strings.Repeat("x", 1025), "            "} {
		if _, err := HashPassword(password); err == nil {
			t.Fatal("accepted invalid password")
		}
	}
}

func TestAccountInputNormalization(t *testing.T) {
	input, err := normalizeInput(AccountInput{Name: " Ana ", Login: " ANA@EXAMPLE.TEST "})
	if err != nil || input.Name != "Ana" || input.Login != "ana@example.test" {
		t.Fatalf("normalization=%+v error=%v", input, err)
	}
	for _, input := range []AccountInput{{Name: "", Login: "ana"}, {Name: "Ana", Login: "a"}, {Name: "Ana\n", Login: "invalid login"}, {Name: strings.Repeat("a", 161), Login: "ana"}} {
		if _, err := normalizeInput(input); err == nil {
			t.Fatalf("accepted invalid account: %+v", input)
		}
	}
}
