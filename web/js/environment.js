// Which installation this page is served from, so that testing and a local stack cannot be mistaken
// for the real intranet (the three look exactly alike). It is decided from the address alone, so it
// needs no setting on the server: a host with `testing` as one of its labels (testing.katiuskas.es,
// and local.testing.… on the tablet) is the testing environment, and localhost or an IP address is a
// development stack. Any other address is production and gets no mark.

/** The name to show for a non-production installation, or null for production. */
function environmentLabel(hostname = window.location.hostname) {
  const host = hostname.toLowerCase();
  if (host.split('.').includes('testing')) return 'Pruebas';
  if (host === 'localhost' || host === '[::1]' || /^\d{1,3}(\.\d{1,3}){3}$/.test(host)) {
    return 'Local';
  }
  return null;
}

/** Puts the label in front of the title of the page, once. Returns the label (null in production). */
function markEnvironmentInTitle() {
  const label = environmentLabel();
  if (label && !document.title.startsWith(`[${label}]`)) {
    document.title = `[${label}] ${document.title}`;
  }
  return label;
}

export { environmentLabel, markEnvironmentInTitle };
