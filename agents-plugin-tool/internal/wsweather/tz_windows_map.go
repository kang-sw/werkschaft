package wsweather

var windowsZones = map[string]string{"Korea Standard Time": "Asia/Seoul", "Tokyo Standard Time": "Asia/Tokyo", "China Standard Time": "Asia/Shanghai", "Taipei Standard Time": "Asia/Taipei", "India Standard Time": "Asia/Kolkata", "Eastern Standard Time": "America/New_York", "Central Standard Time": "America/Chicago", "Mountain Standard Time": "America/Denver", "Pacific Standard Time": "America/Los_Angeles", "GMT Standard Time": "Europe/London", "W. Europe Standard Time": "Europe/Berlin", "Romance Standard Time": "Europe/Paris", "Russian Standard Time": "Europe/Moscow", "AUS Eastern Standard Time": "Australia/Sydney", "E. South America Standard Time": "America/Sao_Paulo", "UTC": "Etc/UTC"}

func WindowsTimeZoneToIANA(k string) (string, bool) { z, ok := windowsZones[k]; return z, ok }
