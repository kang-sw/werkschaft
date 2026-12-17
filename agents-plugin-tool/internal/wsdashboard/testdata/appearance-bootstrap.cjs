const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const template = fs.readFileSync(path.join(__dirname, '../assets/dashboard.tmpl'), 'utf8');
const source = template.match(/{{define "appearance-fonts"}}<script>([\s\S]*?)<\/script>{{end}}/)[1];
module.exports = function bootstrap(window, document = {documentElement: {dataset: {}, style: {setProperty() {}, removeProperty() {}}}}) {
  vm.runInNewContext(source, {window, document});
};
