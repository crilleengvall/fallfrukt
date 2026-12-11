package main

import "strings"

// Partikoder som förekommer i riksdagens data. Okänd kod avbryter körningen,
// så att ett nytt parti läggs till medvetet här i stället för att smyga in.
type partiInfo struct {
	Namn string
	Slug string
}

var partiTabell = map[string]partiInfo{
	"S":   {"Socialdemokraterna", "socialdemokraterna"},
	"M":   {"Moderaterna", "moderaterna"},
	"SD":  {"Sverigedemokraterna", "sverigedemokraterna"},
	"C":   {"Centerpartiet", "centerpartiet"},
	"V":   {"Vänsterpartiet", "vansterpartiet"},
	"KD":  {"Kristdemokraterna", "kristdemokraterna"},
	"KDS": {"Kristdemokratiska samhällspartiet", "kristdemokratiska-samhallspartiet"},
	"L":   {"Liberalerna", "liberalerna"},
	"FP":  {"Folkpartiet liberalerna", "folkpartiet"},
	"MP":  {"Miljöpartiet de gröna", "miljopartiet"},
	"NYD": {"Ny demokrati", "ny-demokrati"},
	"-":   {"Partilösa", "partilosa"},
}

func checkParti(s string) (string, error) {
	k := strings.ToUpper(strings.TrimSpace(s))
	if _, ok := partiTabell[k]; !ok {
		return "", fieldErr{"parti", s, "okänd partikod; lägg till den i partier.go"}
	}
	return k, nil
}
