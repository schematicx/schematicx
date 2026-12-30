package factoryedit

// Folder is the part of *os.Root a save writes through, so a test can make one of its calls fail.
type Folder = folder

// WriteAll writes edit into root all or nothing, as Save does once the edit is clean.
func WriteAll(root Folder, edit Edit) error { return writeAll(root, edit) }
