package update

// TrustedKeys sind die öffentlichen Ed25519-Schlüssel (base64), mit denen
// Releases unterschrieben sein müssen. Der private Schlüssel liegt nur als
// GitHub-Secret HOTELMAIL_SIGNING_KEY im Repository (siehe docs/UPDATES.md).
//
// Schlüsselwechsel: neuen Schlüssel hier zusätzlich eintragen, mit dem ALTEN
// Schlüssel ein Release signieren, erst danach den alten entfernen.
// Ist die Liste leer, installiert HotelMail keine Updates (zeigt sie nur an).
var TrustedKeys = []string{
	"/GjhvsXN6E/Vn9VvxMkwHaMdVm3ktHfLVz9gkWu4M8k=", // eingerichtet am 11.12.2026
}
