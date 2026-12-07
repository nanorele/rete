//go:build linux

package mitm

const (
	trustInstalledBanner         = "CA installed into the system trust store • browsers keep their own stores — see \"Import guide\""
	trustInstalledElevatedBanner = trustInstalledBanner
	foreignCANote                = "A Rete CA that does not belong to this profile is in the system trust store. Remove deletes it."
	chromeGuideTitle             = "Chrome / Chromium / Edge (NSS database)"
)

func chromeEdgeSteps(installed bool) []string {
	if installed {
		return []string{
			"Already trusted — the root is in the shared NSS database (~/.pki/nssdb).",
			"Restart open browser windows to re-read the database.",
		}
	}
	return []string{
		"Click Install: the root goes into the system trust store (you are asked for your password) and, when certutil (libnss3-tools / nss-tools) is installed, into ~/.pki/nssdb.",
		"Without certutil: open chrome://certificate-manager → Custom → Trusted Certificates → Import → pick rete-ca.crt.",
		"Restart open browser windows.",
	}
}
