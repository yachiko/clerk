package util

import "os"

// ownedByCurrentUser always reports true: the Windows temp directory is part of
// the user's profile.
func ownedByCurrentUser(os.FileInfo) bool { return true }
