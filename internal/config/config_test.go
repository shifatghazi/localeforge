package config

import "testing"

func TestCleanPostgresDSN(t *testing.T) {
	cases := map[string]string{
		"postgresql://u:p@ep-x.neon.tech/db?sslmode=require&channel_binding=require": "postgresql://u:p@ep-x.neon.tech/db?sslmode=require",
		"postgres://lf:lf@postgres:5432/tm?sslmode=disable":                          "postgres://lf:lf@postgres:5432/tm?sslmode=disable",
		"host=localhost dbname=tm":                                                   "host=localhost dbname=tm",
	}
	for in, want := range cases {
		if got := cleanPostgresDSN(in); got != want {
			t.Errorf("cleanPostgresDSN(%q) = %q, want %q", in, got, want)
		}
	}
}
