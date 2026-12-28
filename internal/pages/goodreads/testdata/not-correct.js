  var widget_code = '  This <a rel=\"nofollow\" href=\"https://www.goodreads.com/\">Goodreads<\/a>\n  widget is not correct.\n  <a rel=\"nofollow\" href=\"https://www.goodreads.com/user/edit#widgets\">Get the corrected widget code.<\/a>\n'
  var widget_div = document.getElementById('gr_custom_widget_2')
  if (widget_div) {
    widget_div.innerHTML = widget_code
  }
  else {
    document.write(widget_code)
  }