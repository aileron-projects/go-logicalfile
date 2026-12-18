package logicalfile

// errCrossDevice is the error that os.Rename returns
// when the source and the destination are on different drives.
var errCrossDevice error = errNotSameDevice
