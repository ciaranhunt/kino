package auth

import "testing"

func TestValidNewPasswordUsesCharacterCount(t *testing.T) {
	if ValidNewPassword("密码密码") {
		t.Fatal("accepted four password characters because they occupy twelve UTF-8 bytes")
	}
	if !ValidNewPassword("十二个字符组成的密码策略") {
		t.Fatal("rejected twelve password characters")
	}
}

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	valid, err := VerifyPassword(hash, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !valid {
		t.Fatal("correct password did not verify")
	}
	valid, err = VerifyPassword(hash, "incorrect password")
	if err != nil {
		t.Fatal(err)
	}
	if valid {
		t.Fatal("incorrect password verified")
	}
}

func TestVerifyPasswordRejectsMalformedHash(t *testing.T) {
	if _, err := VerifyPassword("not-an-argon-hash", "password"); err == nil {
		t.Fatal("expected malformed hash to fail")
	}
}

func TestParseHashParameters(t *testing.T) {
	memory, iterations, parallelism, err := parseHashParameters("m=65536,t=3,p=2")
	if err != nil {
		t.Fatal(err)
	}
	if memory != 65536 || iterations != 3 || parallelism != 2 {
		t.Fatalf("unexpected parsed params: %d/%d/%d", memory, iterations, parallelism)
	}
	if _, _, _, err := parseHashParameters("m=x,t=3,p=2"); err == nil {
		t.Fatal("expected invalid number to fail")
	}
}
