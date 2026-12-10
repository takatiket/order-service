package ticket

// Actor adalah pemanggil terautentikasi di sisi penyelenggara, diisi dari
// klaim token (bukan dari header atau body kiriman klien).
type Actor struct {
	UserID  int64
	IsAdmin bool
}

// Owns melaporkan apakah actor boleh mengelola event milik authorID. Nilai nol
// (actor tanpa identitas atau event tanpa pemilik) tidak memiliki apa pun;
// hanya admin yang boleh mengelola event tanpa pemilik.
func (a Actor) Owns(authorID int64) bool {
	return a.IsAdmin || (a.UserID > 0 && a.UserID == authorID)
}
