//go:build !race

package main

// Depth 6 reaches 111,805 states in about 8 seconds on an Apple silicon Mac;
// depth 7 would take several times longer.
const serialExploreDepth = 6
