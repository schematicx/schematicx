package factory

import "testing"

func TestBreak_Temporary(t *testing.T) { t.Fatal("deliberate break to show check fails when check-go fails") }
