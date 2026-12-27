export default {
  build: {
    // No subfolder in dist. Dropbox and similar tools can lock one while Vite deletes it.
    assetsDir: '',
    // The first versions with light-dark(). For older ones Vite rewrites it to follow only the system.
    cssTarget: ['chrome123', 'safari17.5'],
  },
}
