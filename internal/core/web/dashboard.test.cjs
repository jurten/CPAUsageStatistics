const { test } = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');

test('the inline dashboard script parses before deployment', () => {
  const html = fs.readFileSync(__dirname + '/dashboard.html', 'utf8');
  new vm.Script(html.split('<script>')[1].split('</script>')[0]);
});
