// No subfolder in dist. Dropbox and similar tools can lock one while Vite deletes it.
export default { build: { assetsDir: '' } }
