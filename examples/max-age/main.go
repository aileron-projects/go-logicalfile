package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/aileron-projects/go-logicalfile"
)

// Use the last modification time to calculate file ages.
var config1 = &logicalfile.FileConfig{
	DstDir:       "./logs",
	Pattern:      "application.%i.log",
	MaxAge:       30 * time.Second,
	UseParsedAge: false, // Use the last modification time.
	MaxBytes:     500,   // For a single file.
}

// Use the timestamp parsed from the file name to calculate file ages.
// The timestamp is the time when the file was archived.
var config2 = &logicalfile.FileConfig{
	DstDir:       "./logs",
	Pattern:      "application.%Y-%M-%D.%h-%m-%s.log",
	ActiveFile:   "application.log", // Set.
	MaxAge:       30 * time.Second,
	UseParsedAge: true, // Parse the timestamp from the file name.
	MaxBytes:     500,  // For a single file.
}

// Use the timestamp parsed from the file name to calculate file ages.
// The timestamp is the time when the file was created.
var config3 = &logicalfile.FileConfig{
	DstDir:       "./logs",
	Pattern:      "application.%Y-%M-%D.%h-%m-%s.log",
	ActiveFile:   "", // Not set.
	MaxAge:       30 * time.Second,
	UseParsedAge: true, // Parse the timestamp from the file name.
	MaxBytes:     500,  // For a single file.
}

func main() {
	_ = config1
	_ = config2
	_ = config3

	f, err := logicalfile.NewFile(config3)
	if err != nil {
		panic(err)
	}
	defer f.Close()

	counter := 0
	for {
		counter++
		t := time.Now().Format("15:04:05.000")
		fmt.Fprintf(f, "%04d: %s %s\n", counter, t, strings.Repeat("1234567890", 3)) // 50 bytes per line.
		time.Sleep(500 * time.Millisecond)                                           // 100 bytes per second.
	}
}
