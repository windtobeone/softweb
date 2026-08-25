package fetcher

import (
	"testing"
)

func TestDecode360BuData(t *testing.T) {
	// 真实抓包样本: 融易汇 2000004474
	sampleBuData := "aHR0cDo=||||||Y2RzLWJpZy4zNjB0cGNkbi5jb20=|||YXV0bw==|||MjAyMzAzMjE=|||MjAwMDAwNDQ3NF9kZTRhOGFkZmU5NmJmYWYxMmQ4ZjQ1M2JkNTgzZTYwMC5leGU/dGltZT0xNzg3NTk1NjIyJnNpZ249MWIwYTI0MjVjYzNhMjMwYWRhNWZlNzkwYTlmNDUyMDk="
	
	decoded := Decode360BuData(sampleBuData)
	expectedPrefix := "https://cds-big.360tpcdn.com/auto/20230321/2000004474_de4a8adfe96bfaf12d8f453bd583e600.exe"

	if len(decoded) == 0 {
		t.Fatalf("Decode360BuData returned empty string")
	}

	if decoded[:len(expectedPrefix)] != expectedPrefix {
		t.Errorf("Decoded URL mismatch.\nGot:  %s\nWant: %s", decoded, expectedPrefix)
	}
}
