//go:build !linux

package mitm

const (
	trustInstalledBanner         = "CA installed into Windows trust • Firefox needs manual import — see \"Import guide\""
	trustInstalledElevatedBanner = "CA installed into Windows trust (after elevation) • Firefox needs manual import — see \"Import guide\""
	foreignCANote                = "A Rete CA that does not belong to this profile is in the Windows trust store. Remove deletes it."
	chromeGuideTitle             = "Chrome / Edge (Windows trust)"
)

func chromeEdgeSteps(installed bool) []string {
	if installed {
		return []string{
			"Already trusted — Install added our root to Windows LocalMachine\\Root.",
			"Restart open Chrome / Edge windows to re-read the trust store.",
		}
	}
	return []string{
		"Click Install (admin). Chrome and Edge share the Windows trust store.",
		"Restart open browser windows.",
	}
}

func ChromeTrustInstalled(ca *CA) bool { return trustInstalledForFn(ca) }
