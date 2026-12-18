package auth

import "testing"

func TestCheckPIN(t *testing.T) {
	for _, bad := range []string{"", "12345", "1234567890123", "12a456", "123456", "654321", "000000", "111111",
		"121212", "123123", "45674567", "12 456"} {
		if CheckPIN(bad) == nil {
			t.Errorf("PIN %q sollte abgelehnt werden", bad)
		}
	}
	for _, good := range []string{"583920", "102938", "1357924", "246810", "908172635"} {
		if err := CheckPIN(good); err != nil {
			t.Errorf("PIN %q abgelehnt: %v", good, err)
		}
	}
	h, err := HashPIN("583920")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := VerifyPassword("583920", h); !ok {
		t.Fatal("richtige PIN nicht erkannt")
	}
	if ok, _ := VerifyPassword("583921", h); ok {
		t.Fatal("falsche PIN angenommen")
	}
}
