package subsonic

// MockData provides fallback / demo data when no Subsonic server is configured or when offline.
var MockArtists = []Artist{
	{ID: "art-1", Name: "Daft Punk", AlbumCount: 3, CoverArt: "cov-1"},
	{ID: "art-2", Name: "Pink Floyd", AlbumCount: 4, CoverArt: "cov-2"},
	{ID: "art-3", Name: "Radiohead", AlbumCount: 3, CoverArt: "cov-3"},
	{ID: "art-4", Name: "Aphex Twin", AlbumCount: 2, CoverArt: "cov-4"},
	{ID: "art-5", Name: "Miles Davis", AlbumCount: 2, CoverArt: "cov-5"},
	{ID: "art-6", Name: "Chico Buarque", AlbumCount: 2, CoverArt: "cov-6"},
	{ID: "art-7", Name: "Boards of Canada", AlbumCount: 2, CoverArt: "cov-7"},
}

var MockAlbums = map[string][]Album{
	"art-1": {
		{ID: "alb-101", Title: "Discovery", Artist: "Daft Punk", ArtistID: "art-1", Year: 2001, SongCount: 4, Duration: 1045, CoverArt: "cov-101"},
		{ID: "alb-102", Title: "Random Access Memories", Artist: "Daft Punk", ArtistID: "art-1", Year: 2013, SongCount: 3, Duration: 960, CoverArt: "cov-102"},
		{ID: "alb-103", Title: "Homework", Artist: "Daft Punk", ArtistID: "art-1", Year: 1997, SongCount: 3, Duration: 820, CoverArt: "cov-103"},
	},
	"art-2": {
		{ID: "alb-201", Title: "The Dark Side of the Moon", Artist: "Pink Floyd", ArtistID: "art-2", Year: 1973, SongCount: 4, Duration: 1250, CoverArt: "cov-201"},
		{ID: "alb-202", Title: "Wish You Were Here", Artist: "Pink Floyd", ArtistID: "art-2", Year: 1975, SongCount: 3, Duration: 1100, CoverArt: "cov-202"},
	},
	"art-3": {
		{ID: "alb-301", Title: "OK Computer", Artist: "Radiohead", ArtistID: "art-3", Year: 1997, SongCount: 4, Duration: 1190, CoverArt: "cov-301"},
		{ID: "alb-302", Title: "Kid A", Artist: "Radiohead", ArtistID: "art-3", Year: 2000, SongCount: 3, Duration: 930, CoverArt: "cov-302"},
	},
	"art-4": {
		{ID: "alb-401", Title: "Selected Ambient Works 85-92", Artist: "Aphex Twin", ArtistID: "art-4", Year: 1992, SongCount: 3, Duration: 870, CoverArt: "cov-401"},
	},
	"art-5": {
		{ID: "alb-501", Title: "Kind of Blue", Artist: "Miles Davis", ArtistID: "art-5", Year: 1959, SongCount: 3, Duration: 1080, CoverArt: "cov-501"},
	},
	"art-6": {
		{ID: "alb-601", Title: "Construção", Artist: "Chico Buarque", ArtistID: "art-6", Year: 1971, SongCount: 3, Duration: 740, CoverArt: "cov-601"},
	},
	"art-7": {
		{ID: "alb-701", Title: "Music Has the Right to Children", Artist: "Boards of Canada", ArtistID: "art-7", Year: 1998, SongCount: 3, Duration: 900, CoverArt: "cov-701"},
	},
}

var MockSongs = map[string][]Song{
	"alb-101": {
		{ID: "s-1011", Title: "One More Time", Artist: "Daft Punk", Album: "Discovery", AlbumID: "alb-101", Track: 1, Duration: 320, Year: 2001, CoverArt: "cov-101"},
		{ID: "s-1012", Title: "Aerodynamic", Artist: "Daft Punk", Album: "Discovery", AlbumID: "alb-101", Track: 2, Duration: 207, Year: 2001, CoverArt: "cov-101"},
		{ID: "s-1013", Title: "Digital Love", Artist: "Daft Punk", Album: "Discovery", AlbumID: "alb-101", Track: 3, Duration: 298, Year: 2001, CoverArt: "cov-101"},
		{ID: "s-1014", Title: "Harder, Better, Faster, Stronger", Artist: "Daft Punk", Album: "Discovery", AlbumID: "alb-101", Track: 4, Duration: 224, Year: 2001, CoverArt: "cov-101"},
	},
	"alb-102": {
		{ID: "s-1021", Title: "Give Life Back to Music", Artist: "Daft Punk", Album: "Random Access Memories", AlbumID: "alb-102", Track: 1, Duration: 275, Year: 2013, CoverArt: "cov-102"},
		{ID: "s-1022", Title: "Giorgio by Moroder", Artist: "Daft Punk", Album: "Random Access Memories", AlbumID: "alb-102", Track: 2, Duration: 544, Year: 2013, CoverArt: "cov-102"},
		{ID: "s-1023", Title: "Get Lucky", Artist: "Daft Punk", Album: "Random Access Memories", AlbumID: "alb-102", Track: 3, Duration: 369, Year: 2013, CoverArt: "cov-102"},
	},
	"alb-201": {
		{ID: "s-2011", Title: "Speak to Me / Breathe", Artist: "Pink Floyd", Album: "The Dark Side of the Moon", AlbumID: "alb-201", Track: 1, Duration: 238, Year: 1973, CoverArt: "cov-201"},
		{ID: "s-2012", Title: "Time", Artist: "Pink Floyd", Album: "The Dark Side of the Moon", AlbumID: "alb-201", Track: 2, Duration: 421, Year: 1973, CoverArt: "cov-201"},
		{ID: "s-2013", Title: "Money", Artist: "Pink Floyd", Album: "The Dark Side of the Moon", AlbumID: "alb-201", Track: 3, Duration: 382, Year: 1973, CoverArt: "cov-201"},
		{ID: "s-2014", Title: "Us and Them", Artist: "Pink Floyd", Album: "The Dark Side of the Moon", AlbumID: "alb-201", Track: 4, Duration: 462, Year: 1973, CoverArt: "cov-201"},
	},
	"alb-301": {
		{ID: "s-3011", Title: "Airbag", Artist: "Radiohead", Album: "OK Computer", AlbumID: "alb-301", Track: 1, Duration: 284, Year: 1997, CoverArt: "cov-301"},
		{ID: "s-3012", Title: "Paranoid Android", Artist: "Radiohead", Album: "OK Computer", AlbumID: "alb-301", Track: 2, Duration: 383, Year: 1997, CoverArt: "cov-301"},
		{ID: "s-3013", Title: "Subterranean Homesick Alien", Artist: "Radiohead", Album: "OK Computer", AlbumID: "alb-301", Track: 3, Duration: 267, Year: 1997, CoverArt: "cov-301"},
		{ID: "s-3014", Title: "Karma Police", Artist: "Radiohead", Album: "OK Computer", AlbumID: "alb-301", Track: 4, Duration: 261, Year: 1997, CoverArt: "cov-301"},
	},
	"alb-501": {
		{ID: "s-5011", Title: "So What", Artist: "Miles Davis", Album: "Kind of Blue", AlbumID: "alb-501", Track: 1, Duration: 562, Year: 1959, CoverArt: "cov-501"},
		{ID: "s-5012", Title: "Freddie Freeloader", Artist: "Miles Davis", Album: "Kind of Blue", AlbumID: "alb-501", Track: 2, Duration: 586, Year: 1959, CoverArt: "cov-501"},
		{ID: "s-5013", Title: "Blue in Green", Artist: "Miles Davis", Album: "Kind of Blue", AlbumID: "alb-501", Track: 3, Duration: 337, Year: 1959, CoverArt: "cov-501"},
	},
	"alb-601": {
		{ID: "s-6011", Title: "Deus Lhe Pague", Artist: "Chico Buarque", Album: "Construção", AlbumID: "alb-601", Track: 1, Duration: 200, Year: 1971, CoverArt: "cov-601"},
		{ID: "s-6012", Title: "Construção", Artist: "Chico Buarque", Album: "Construção", AlbumID: "alb-601", Track: 2, Duration: 384, Year: 1971, CoverArt: "cov-601"},
		{ID: "s-6013", Title: "Valsinha", Artist: "Chico Buarque", Album: "Construção", AlbumID: "alb-601", Track: 3, Duration: 120, Year: 1971, CoverArt: "cov-601"},
	},
}
