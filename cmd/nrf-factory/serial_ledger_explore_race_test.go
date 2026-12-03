//go:build race

package main

// Under -race depth 6 took 142 seconds and depth 5 took 29 on an Apple
// silicon Mac, so race builds explore one level less.
const serialExploreDepth = 5
