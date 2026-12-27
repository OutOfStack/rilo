// Runs before the first paint, so the page never flashes in the other theme. Go puts the saved theme in the address.
document.documentElement.style.colorScheme = new URLSearchParams(location.search).get('theme') ?? ''
